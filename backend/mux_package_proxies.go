package backend

import (
	"archive/zip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"

	"ant-chrome/backend/internal/browser"
)

// 实例包里的代理账号密码和订阅地址。
//
// 导出时默认不带，只留代理的名称，导入时按名称匹配本机的代理，匹配不到就要求重新选择。
// 要带的话必须设密码，和登录态用同一个密码加密，放在单独的文件里。
// 旧版导出的包把它们明文写在 database.json 里，照原来的方式导入。

const (
	packageProxySecretPath  = "proxy-credentials.json"
	packageProxySecretLimit = 64 * 1024 * 1024
)

// PackageProxyRef 是没有随包带上配置的代理。
type PackageProxyRef struct {
	ProxyID   string `json:"proxyId"`
	ProxyName string `json:"proxyName"`
	GroupName string `json:"groupName,omitempty"`
}

// packageProxySecrets 是加密保存的部分。
type packageProxySecrets struct {
	Proxies  []ProfilePackageDatabaseProxy  `json:"proxies"`
	Profiles map[string]packageProfileProxy `json:"profiles"`
}

type packageProfileProxy struct {
	ProxyConfig string `json:"proxyConfig,omitempty"`
	SourceID    string `json:"sourceId,omitempty"`
	SourceURL   string `json:"sourceUrl,omitempty"`
}

// stripPackageProxies 把账号和订阅地址从要写进包里的数据中拿出来，返回替换后的实例列表和拿出来的内容。
func stripPackageProxies(snapshot *ProfilePackageDatabase, profiles []browser.Profile) ([]browser.Profile, packageProxySecrets) {
	secrets := packageProxySecrets{Proxies: snapshot.Proxies, Profiles: map[string]packageProfileProxy{}}
	names := map[string]string{}
	kept := []ProfilePackageDatabaseProxy{}
	for _, item := range snapshot.Proxies {
		if isDirectProxy(item.ProxyConfig) {
			kept = append(kept, item)
			continue
		}
		snapshot.ProxyRefs = append(snapshot.ProxyRefs, PackageProxyRef{ProxyID: item.ProxyId, ProxyName: item.ProxyName, GroupName: item.GroupName})
		names[backupImportIDKey(item.ProxyId)] = item.ProxyName
	}
	snapshot.Proxies = kept
	strip := func(source []browser.Profile) []browser.Profile {
		stripped := append([]browser.Profile{}, source...)
		for index := range stripped {
			profile := &stripped[index]
			secrets.Profiles[profile.ProfileId] = packageProfileProxy{ProxyConfig: profile.ProxyConfig, SourceID: profile.ProxyBindSourceID, SourceURL: profile.ProxyBindSourceURL}
			profile.ProxyBindSourceID, profile.ProxyBindSourceURL = "", ""
			if name := names[backupImportIDKey(profile.ProxyId)]; name != "" {
				profile.ProxyBindName = name
			}
			pooled := strings.TrimSpace(profile.ProxyId) != "" && !isDirectProxy(profile.ProxyConfig)
			if pooled || !isPlainProxyAddress(profile.ProxyConfig) {
				profile.ProxyConfig = ""
			}
		}
		return stripped
	}
	snapshot.Profiles = strip(snapshot.Profiles)
	return strip(profiles), secrets
}

// packageDroppedProxyWarnings 是直接填在实例里、因为带账号没有写进包里的代理。
func packageDroppedProxyWarnings(secrets packageProxySecrets, stripped []browser.Profile) []string {
	warnings := []string{}
	for _, profile := range stripped {
		if profile.ProxyId == "" && profile.ProxyConfig == "" && strings.TrimSpace(secrets.Profiles[profile.ProfileId].ProxyConfig) != "" {
			warnings = append(warnings, fmt.Sprintf("实例「%s」的代理带账号密码，没有写进实例包，请重新填写后再启动", profile.ProfileName))
		}
	}
	return warnings
}

func isDirectProxy(config string) bool {
	return strings.EqualFold(strings.TrimSpace(config), "direct://")
}

// isPlainProxyAddress 表示只有地址、没有账号，例如 direct:// 和 socks5://127.0.0.1:1080。
func isPlainProxyAddress(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || strings.Trim(parsed.Path, "/") != "" {
		return false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "direct", "http", "https", "socks5":
		return true
	}
	return false
}

func sealPackageProxies(secrets packageProxySecrets, password string) ([]byte, error) {
	payload, err := json.Marshal(secrets)
	if err != nil {
		return nil, fmt.Errorf("序列化代理账号失败: %w", err)
	}
	salt := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	gcm, err := packageProxyCipher(password, salt)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	encode := base64.RawStdEncoding.EncodeToString
	return json.Marshal(portableSessionEnvelope{
		Format: profilePackageFormat, Version: portableSessionVersion, KDF: portableSessionKDF,
		Salt: encode(salt), Nonce: encode(nonce), Ciphertext: encode(gcm.Seal(nil, nonce, payload, []byte(packageProxySecretPath))),
	})
}

func openPackageProxies(sealed []byte, password string) (packageProxySecrets, error) {
	var envelope portableSessionEnvelope
	if err := json.Unmarshal(sealed, &envelope); err != nil || envelope.Format != profilePackageFormat ||
		envelope.Version != portableSessionVersion || envelope.KDF != portableSessionKDF {
		return packageProxySecrets{}, fmt.Errorf("实例包里的代理账号文件格式无效")
	}
	parts := [3][]byte{}
	for index, value := range []string{envelope.Salt, envelope.Nonce, envelope.Ciphertext} {
		decoded, err := base64.RawStdEncoding.DecodeString(value)
		if err != nil || len(decoded) == 0 {
			return packageProxySecrets{}, fmt.Errorf("实例包里的代理账号文件已损坏")
		}
		parts[index] = decoded
	}
	gcm, err := packageProxyCipher(password, parts[0])
	if err != nil {
		return packageProxySecrets{}, err
	}
	if len(parts[1]) != gcm.NonceSize() {
		return packageProxySecrets{}, fmt.Errorf("实例包里的代理账号文件已损坏")
	}
	payload, err := gcm.Open(nil, parts[1], parts[2], []byte(packageProxySecretPath))
	if err != nil {
		return packageProxySecrets{}, fmt.Errorf("迁移密码错误或文件已损坏，无法读取代理账号")
	}
	var secrets packageProxySecrets
	if err := json.Unmarshal(payload, &secrets); err != nil {
		return packageProxySecrets{}, fmt.Errorf("解析代理账号失败: %w", err)
	}
	return secrets, nil
}

func packageProxyCipher(password string, salt []byte) (cipher.AEAD, error) {
	key, err := derivePortableSessionKey(password, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func findPackageProxySecret(files []*zip.File) *zip.File {
	for _, file := range files {
		if file.Name == packageProxySecretPath {
			return file
		}
	}
	return nil
}

// unlockProxies 解密代理账号并放回快照，之后的导入和旧格式的包一样处理。
func (contents *profilePackageContents) unlockProxies(password string) error {
	if contents.ProxySecret == nil || contents.DatabaseSnapshot == nil {
		return nil
	}
	if password == "" {
		return fmt.Errorf("该实例包包含密码保护的代理账号，请输入导出时设置的迁移密码")
	}
	if contents.ProxySecret.UncompressedSize64 > packageProxySecretLimit {
		return fmt.Errorf("实例包里的代理账号文件过大")
	}
	reader, err := contents.ProxySecret.Open()
	if err != nil {
		return fmt.Errorf("读取代理账号失败: %w", err)
	}
	defer reader.Close()
	sealed, err := io.ReadAll(io.LimitReader(reader, packageProxySecretLimit))
	if err != nil {
		return fmt.Errorf("读取代理账号失败: %w", err)
	}
	secrets, err := openPackageProxies(sealed, password)
	if err != nil {
		return err
	}
	contents.DatabaseSnapshot.Proxies, contents.DatabaseSnapshot.ProxyRefs = secrets.Proxies, nil
	for index := range contents.DatabaseSnapshot.Profiles {
		profile := &contents.DatabaseSnapshot.Profiles[index]
		if saved, ok := secrets.Profiles[profile.ProfileId]; ok {
			profile.ProxyConfig, profile.ProxyBindSourceID, profile.ProxyBindSourceURL = saved.ProxyConfig, saved.SourceID, saved.SourceURL
		}
	}
	contents.Profiles = contents.DatabaseSnapshot.Profiles
	return nil
}

// matchPackageProxyRefs 给没有带配置的代理找本机对应的代理：ID 和名称都相同，或者名称只有一个匹配。
func matchPackageProxyRefs(tx *sql.Tx, refs []PackageProxyRef, mappings map[string]string, values map[string]browser.Proxy, warnings *[]string) error {
	if len(refs) == 0 {
		return nil
	}
	rows, err := tx.Query(`SELECT proxy_id, proxy_name, proxy_config FROM browser_proxies`)
	if err != nil {
		return fmt.Errorf("读取现有代理失败: %w", err)
	}
	defer rows.Close()
	byID, byName := map[string]browser.Proxy{}, map[string][]browser.Proxy{}
	for rows.Next() {
		var item browser.Proxy
		if err := rows.Scan(&item.ProxyId, &item.ProxyName, &item.ProxyConfig); err != nil {
			return err
		}
		byID[backupImportIDKey(item.ProxyId)] = item
		byName[backupImportTextKey(item.ProxyName)] = append(byName[backupImportTextKey(item.ProxyName)], item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, ref := range refs {
		key, nameKey := backupImportIDKey(ref.ProxyID), backupImportTextKey(ref.ProxyName)
		if same, ok := byID[key]; ok && backupImportTextKey(same.ProxyName) == nameKey {
			mappings[key], values[key] = same.ProxyId, same
			continue
		}
		if hits := byName[nameKey]; nameKey != "" && len(hits) == 1 {
			mappings[key], values[key] = hits[0].ProxyId, hits[0]
			appendProfilePackageWarning(warnings, fmt.Sprintf("代理「%s」按名称匹配到本机的同名代理，请确认是同一个出口", ref.ProxyName))
		}
	}
	return nil
}

func packageProxyRefsAsProxies(refs []PackageProxyRef) []browser.Proxy {
	proxies := make([]browser.Proxy, 0, len(refs))
	for _, ref := range refs {
		proxies = append(proxies, browser.Proxy{ProxyId: ref.ProxyID, ProxyName: ref.ProxyName, GroupName: ref.GroupName})
	}
	return proxies
}

// clearUnmatchedPackageProxy 本机没有对应的代理时清掉绑定，要求重新选择。启动时没有代理会被拒绝，不会变成直连。
func clearUnmatchedPackageProxy(refs []PackageProxyRef, profile *browser.Profile, warnings *[]string) bool {
	for _, ref := range refs {
		if backupImportIDKey(ref.ProxyID) != backupImportIDKey(profile.ProxyId) {
			continue
		}
		profile.ProxyId, profile.ProxyConfig, profile.ProxyBindName = "", "", ref.ProxyName
		profile.ProxyBindError = fmt.Sprintf("%s实例包里没有带代理「%s」的账号，本机也没有唯一的同名代理，请重新选择（不会自动改为直连）", proxyBindClearedPrefix, ref.ProxyName)
		appendProfilePackageWarning(warnings, fmt.Sprintf("实例「%s」用的代理「%s」没有随包带上配置，请重新选择代理后再启动", profile.ProfileName, ref.ProxyName))
		return true
	}
	return false
}

func savePackageBindError(tx *sql.Tx, profile browser.Profile) error {
	if profile.ProxyBindError == "" {
		return nil
	}
	if _, err := tx.Exec(`UPDATE browser_profiles SET proxy_bind_error = ? WHERE profile_id = ?`, profile.ProxyBindError, profile.ProfileId); err != nil {
		return fmt.Errorf("恢复实例代理状态失败(%s): %w", profile.ProfileName, err)
	}
	return nil
}
