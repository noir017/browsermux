package webui

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie   = "browsermux_session"
	sessionLifetime = 7 * 24 * time.Hour

	// 一分钟内连续输错这么多次就暂停登录，已经登录的页面不受影响。
	maxFailuresPerMinute = 8

	// MinPasswordLength 是密码最短长度。登录后可以运行任意脚本，等于完全控制这台机器上的程序。
	MinPasswordLength = 8

	pbkdf2Iterations = 600_000
)

// HashPassword 返回可以写进配置文件的密码摘要。
func HashPassword(password string) (string, error) {
	if len(password) < MinPasswordLength {
		return "", fmt.Errorf("密码至少需要 %d 个字符", MinPasswordLength)
	}
	return hashPassword(password, pbkdf2Iterations)
}

func hashPassword(password string, iterations int) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return "", err
	}
	encode := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations, encode(salt), encode(key)), nil
}

func verifyPassword(hash, password string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 1 || iterations > 10_000_000 {
		return false
	}
	salt, saltErr := base64.RawStdEncoding.DecodeString(parts[2])
	want, wantErr := base64.RawStdEncoding.DecodeString(parts[3])
	if saltErr != nil || wantErr != nil || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iterations, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// RandomToken 返回不可猜测的随机字符串，可用作会话标识或初始密码。
func RandomToken() string {
	data := make([]byte, 18)
	if _, err := rand.Read(data); err != nil {
		panic(err) // 系统随机数不可用时不能继续
	}
	return base64.RawURLEncoding.EncodeToString(data)
}

var (
	errWrongPassword = errors.New("密码不对")
	errTooManyTries  = errors.New("输错次数太多，请一分钟后再试")
)

type auth struct {
	mu       sync.Mutex
	hash     string
	sessions map[[sha256.Size]byte]time.Time
	// ended 记着已经失效的会话是为什么失效的，好告诉用户。
	ended    map[[sha256.Size]byte]string
	failures []time.Time
	// verifyMu 让密码校验逐个进行：每次校验都很耗 CPU，不能被人用大量请求拖垮。
	verifyMu sync.Mutex
}

// setHash 更换密码，同时让所有已登录的页面退出。
func (a *auth) setHash(hash string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if hash != a.hash {
		a.ended = map[[sha256.Size]byte]string{}
		for key := range a.sessions {
			a.ended[key] = endedByPassword
		}
		a.hash, a.sessions = hash, map[[sha256.Size]byte]time.Time{}
	}
}

// 登录失效的原因，网页和登录页据此显示说明。
const (
	endedByPassword = "password"
	endedByTime     = "expired"
	endedByRestart  = "restarted"
)

// whyEnded 返回这个请求的登录为什么失效，没有登录过时为空。
func (a *auth) whyEnded(r *http.Request) string {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		return ""
	}
	key := sha256.Sum256([]byte(cookie.Value))
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.sessions[key]; ok {
		return endedByTime
	}
	if reason := a.ended[key]; reason != "" {
		return reason
	}
	return endedByRestart // 会话只存在内存里，重启后都不认识了
}

func (a *auth) login(password string) (token string, err error) {
	a.verifyMu.Lock()
	defer a.verifyMu.Unlock()

	now := time.Now()
	a.mu.Lock()
	recent := a.failures[:0]
	for _, at := range a.failures {
		if now.Sub(at) < time.Minute {
			recent = append(recent, at)
		}
	}
	a.failures = recent
	hash, blocked := a.hash, len(recent) >= maxFailuresPerMinute
	a.mu.Unlock()
	if blocked {
		return "", errTooManyTries
	}

	matched := hash != "" && verifyPassword(hash, password)
	a.mu.Lock()
	defer a.mu.Unlock()
	// 校验期间密码可能已经改了。
	if !matched || hash != a.hash {
		a.failures = append(a.failures, now)
		return "", errWrongPassword
	}
	a.failures = nil
	for key, expires := range a.sessions {
		if now.After(expires) {
			delete(a.sessions, key)
			if a.ended == nil {
				a.ended = map[[sha256.Size]byte]string{}
			}
			a.ended[key] = endedByTime
		}
	}
	token = RandomToken()
	a.sessions[sha256.Sum256([]byte(token))] = now.Add(sessionLifetime)
	return token, nil
}

func (a *auth) valid(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	expires, ok := a.sessions[sha256.Sum256([]byte(cookie.Value))]
	return ok && time.Now().Before(expires)
}

func (a *auth) logout(r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		a.mu.Lock()
		delete(a.sessions, sha256.Sum256([]byte(cookie.Value)))
		a.mu.Unlock()
	}
}

func newSessionCookie(r *http.Request, token string) *http.Cookie {
	cookie := &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		// 反向代理负责 HTTPS 时，请求到这里已经是明文，要看它转发的协议。
		Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	}
	if token == "" {
		cookie.MaxAge = -1
	} else {
		cookie.MaxAge = int(sessionLifetime.Seconds())
	}
	return cookie
}

// PasswordMatches 判断密码与摘要是否一致，避免重启时用同一个密码反复改写配置。
func PasswordMatches(hash, password string) bool { return hash != "" && verifyPassword(hash, password) }
