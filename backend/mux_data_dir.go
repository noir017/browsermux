package backend

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/logger"
	"ant-chrome/mux/dirmove"
)

// 改用户数据根目录，或者改一个实例的数据目录。
//
// 只改设置的话，实例会打开新的空目录，看起来像数据全丢了。所以先告诉用户旧位置还有哪些数据，
// 由用户选搬过去还是留在原处。搬的时候先复制、核对，最后才切换，失败就退回；旧目录不删。

const (
	dataRootMove = "move" // 把现有实例的数据搬到新位置
	dataRootKeep = "keep" // 现有实例继续用原来的目录，只对新实例生效
)

// DataDirPlan 说明改目录会影响什么，给界面询问用户用。Instances 为 0 时不用问。
type DataDirPlan struct {
	From        string `json:"from"`
	To          string `json:"to"`
	Instances   int    `json:"instances"`
	Bytes       int64  `json:"bytes"`
	MoveBlocked string `json:"moveBlocked"`
}

// DataDirResult 是搬迁的结果。
type DataDirResult struct {
	Moved   int    `json:"moved"`
	OldRoot string `json:"oldRoot"`
	// Stay 是仍然在用旧目录的实例，不为空时旧目录不能删。
	Stay []string `json:"stay"`
}

// DataRootPlan 返回把用户数据根目录改成 root 的影响。有实例在运行时返回错误。
func (a *App) DataRootPlan(root string) (DataDirPlan, error) {
	plan, err := a.muxPlanDataRoot(root)
	if err != nil || !plan.Changed {
		return DataDirPlan{}, err
	}
	view := DataDirPlan{From: plan.From, To: plan.To, Instances: len(plan.Follow), MoveBlocked: plan.MoveBlocked}
	for _, dir := range plan.Moves {
		size, err := dirmove.Size(dir.From)
		if err != nil {
			return view, fmt.Errorf("读取 %s 失败: %w", dir.From, err)
		}
		view.Bytes += size
	}
	return view, nil
}

// DataRootChange 修改用户数据根目录。mode 是 move 或 keep；失败时设置和数据都不变。
func (a *App) DataRootChange(root string, mode string) (DataDirResult, error) {
	result := DataDirResult{Stay: []string{}}
	if mode != dataRootMove && mode != dataRootKeep {
		return result, fmt.Errorf("请选择把现有实例的数据搬过去，还是只对新实例生效")
	}
	if a == nil || a.db == nil || a.browserMgr == nil {
		return result, fmt.Errorf("程序还没有启动完成")
	}
	plan, err := a.muxPlanDataRoot(root)
	if err != nil || !plan.Changed {
		return result, err
	}
	result.OldRoot, result.Stay = plan.From, append(result.Stay, plan.Stay...)
	pins, moves := plan.Pins(mode == dataRootMove), plan.Moves
	if mode == dataRootKeep {
		moves = nil
	} else if plan.MoveBlocked != "" {
		return result, errors.New(plan.MoveBlocked)
	}
	err = a.muxRelocate(muxRelocation{
		moves: moves,
		root:  plan.To,
		check: func() error {
			now, err := a.browserMgr.PlanDataRoot(root)
			if err == nil && (!maps.Equal(now.Follow, plan.Follow) || !slices.Equal(now.Moves, plan.Moves)) {
				err = errMovedMeanwhile
			}
			return err
		},
		commit: func() error { return a.muxSwitchDataRoot(root, pins) },
	})
	if err != nil {
		return result, err
	}
	result.Moved = len(plan.Follow) - len(pins)
	// 列表页切换代理时会把旧目录一起提交，所以让它马上重新加载。
	a.emitRuntimeEvent("browser:instance:updated", "")
	logger.New("Browser").Info("用户数据根目录已修改",
		logger.F("from", plan.From), logger.F("to", plan.To), logger.F("mode", mode), logger.F("moved", result.Moved), logger.F("pinned", len(pins)))
	return result, nil
}

// ProfileDataDirPlan 返回把实例的数据目录改成 dir 的影响。实例在运行时返回错误。
func (a *App) ProfileDataDirPlan(profileId string, dir string) (DataDirPlan, error) {
	move, blocked, err := a.muxPlanProfileDir(profileId, dir)
	if err != nil || move.From == move.To || !browser.HasFiles(move.From) {
		return DataDirPlan{}, err
	}
	size, err := dirmove.Size(move.From)
	if err != nil {
		return DataDirPlan{}, fmt.Errorf("读取 %s 失败: %w", move.From, err)
	}
	return DataDirPlan{From: move.From, To: move.To, Instances: 1, Bytes: size, MoveBlocked: blocked}, nil
}

// ProfileDataDirMove 把实例的数据搬到 dir 并改用它；失败时设置和数据都不变。
func (a *App) ProfileDataDirMove(profileId string, dir string) error {
	move, blocked, err := a.muxPlanProfileDir(profileId, dir)
	if err != nil || move.From == move.To {
		return err
	}
	if blocked != "" {
		return errors.New(blocked)
	}
	return a.muxRelocate(muxRelocation{
		moves:      []dirmove.Dir{move},
		root:       filepath.Dir(move.To),
		profileIDs: []string{profileId},
		check: func() error {
			now, _, err := a.browserMgr.PlanProfileDir(profileId, dir)
			if err == nil && now != move {
				err = errMovedMeanwhile
			}
			return err
		},
		commit: func() error { return a.browserMgr.RelocateProfile(profileId, dir) },
	})
}

// muxCheckDataRoot 拦住没有交代怎么处理现有数据就改根目录的保存请求。
func (a *App) muxCheckDataRoot(root string) error {
	plan, err := a.muxPlanDataRoot(root)
	if err != nil {
		return err
	}
	if len(plan.Follow) > 0 {
		return fmt.Errorf("还有 %d 个实例的数据在 %s，请先选择搬过去还是只对新实例生效", len(plan.Follow), plan.From)
	}
	return nil
}

func (a *App) muxPlanDataRoot(root string) (browser.DataRootPlan, error) {
	if a == nil || a.browserMgr == nil {
		return browser.DataRootPlan{}, nil
	}
	a.browserMgr.InitData()
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()
	plan, err := a.browserMgr.PlanDataRoot(root)
	if err != nil || !plan.Changed {
		return plan, err
	}
	return plan, a.muxRequireStopped()
}

func (a *App) muxPlanProfileDir(profileID, dir string) (dirmove.Dir, string, error) {
	if a == nil || a.browserMgr == nil {
		return dirmove.Dir{}, "", fmt.Errorf("程序还没有启动完成")
	}
	a.browserMgr.InitData()
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()
	move, blocked, err := a.browserMgr.PlanProfileDir(profileID, dir)
	if err != nil || move.From == move.To {
		return move, blocked, err
	}
	return move, blocked, a.muxRequireStopped(profileID)
}

var errMovedMeanwhile = errors.New("期间有实例新增或改动，请重试")

// muxRelocation 是一次搬迁。profileIDs 是必须停下来的实例，空表示全部。
type muxRelocation struct {
	moves      []dirmove.Dir
	root       string // 临时目录放在这里，要和新位置在同一个磁盘上
	profileIDs []string
	check      func() error // 副本到位之前，确认计划仍然成立
	commit     func() error // 切换到新位置，失败时自己还原
}

// muxRelocate 复制、核对，在确认没有实例运行、数据没有变过之后切换。任何一步失败都退回。
//
// 复制可能要很久，期间不占用实例锁，界面照常可用，只是不能启动实例。
func (a *App) muxRelocate(relocation muxRelocation) error {
	if err := a.lockMaintenanceWithNotice(nil); err != nil {
		return err
	}
	defer a.maintenanceMu.Unlock()
	if err := a.muxBlockStarts(relocation.profileIDs...); err != nil {
		return err
	}
	defer a.muxAllowStarts()

	move := &dirmove.Move{}
	if len(relocation.moves) > 0 {
		var err error
		if move, err = dirmove.Prepare(relocation.moves, relocation.root, a.muxMoveProgress()); err != nil {
			return fmt.Errorf("搬迁失败，原来的数据和设置没有改动: %w", err)
		}
	}
	if err := a.muxSwitchOver(move, relocation); err != nil {
		move.Rollback()
		return fmt.Errorf("没有改成，原来的数据和设置没有改动: %w", err)
	}
	move.Finish()
	return nil
}

func (a *App) muxSwitchOver(move *dirmove.Move, relocation muxRelocation) error {
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()
	if err := a.muxRequireStopped(relocation.profileIDs...); err != nil {
		return err
	}
	if err := relocation.check(); err != nil {
		return err
	}
	if err := move.Unchanged(); err != nil {
		return err
	}
	if err := move.Place(); err != nil {
		return err
	}
	return relocation.commit()
}

func (a *App) muxBlockStarts(profileIDs ...string) error {
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()
	if err := a.muxRequireStopped(profileIDs...); err != nil {
		return err
	}
	a.mux.movingData = true
	return nil
}

func (a *App) muxAllowStarts() {
	a.browserMgr.Mutex.Lock()
	a.mux.movingData = false
	a.browserMgr.Mutex.Unlock()
}

// muxCheckStartAllowed 在搬迁期间拦住启动。调用时要持有 browserMgr.Mutex。
func (a *App) muxCheckStartAllowed() error {
	if a.mux.movingData {
		return fmt.Errorf("正在搬迁实例数据，完成后才能启动实例")
	}
	return nil
}

// muxRequireStopped 确认实例都没有运行，不指定时检查所有实例。原生实例用的是浏览器原来的目录，不受影响。
// 调用时要持有 browserMgr.Mutex。
func (a *App) muxRequireStopped(profileIDs ...string) error {
	names := []string{}
	for _, profile := range a.muxRunningProfiles(func(id string) bool {
		return (len(profileIDs) == 0 || slices.Contains(profileIDs, id)) && !a.muxIsNative(id)
	}) {
		names = append(names, profile.ProfileName)
	}
	if len(names) == 0 {
		return nil
	}
	return fmt.Errorf("有实例正在运行，请先停止再改目录：%s", strings.Join(names, "、"))
}

// muxRunningProfiles 返回正在运行的实例，按名称排序，包括程序重启后还没有认回来的。只查询一次进程。
// 调用时要持有 browserMgr.Mutex。
func (a *App) muxRunningProfiles(include func(id string) bool) []*BrowserProfile {
	processes, err := muxListBrowserProcesses()
	if err != nil {
		logger.New("Browser").Warn("查找还开着的浏览器失败", logger.F("error", err.Error()))
	}
	running := []*BrowserProfile{}
	for id, profile := range a.browserMgr.Profiles {
		if profile == nil {
			continue
		}
		cmd, dir := a.browserMgr.BrowserProcesses[id], a.browserMgr.ResolveUserDataDir(profile)
		live := isBrowserProfileLive(profile, cmd) ||
			cmd != nil && cmd.Process != nil && cmd.Process.Pid > 0 && isProcessAlive(cmd.Process.Pid) ||
			slices.ContainsFunc(processes, func(process browserUserDataProcess) bool {
				return muxUsesUserDataDir(process.CommandLine, dir)
			})
		if live && include(id) {
			running = append(running, profile)
		}
	}
	slices.SortFunc(running, func(a, b *BrowserProfile) int { return strings.Compare(a.ProfileName, b.ProfileName) })
	return running
}

// muxSwitchDataRoot 改根目录，并把 pins 里的实例改成完整路径。任何一步失败都还原。
func (a *App) muxSwitchDataRoot(root string, pins map[string]string) error {
	previousDirs, err := a.muxSetUserDataDirs(pins)
	if err != nil {
		return err
	}
	previousRoot := a.config.Browser.UserDataRoot
	a.config.Browser.UserDataRoot = strings.TrimSpace(root)
	if err := a.config.Save(a.resolveAppPath("config.yaml")); err != nil {
		a.config.Browser.UserDataRoot = previousRoot
		_, undoErr := a.muxSetUserDataDirs(previousDirs)
		return errors.Join(err, undoErr)
	}
	return nil
}

// muxSetUserDataDirs 在一个事务里改多个实例的数据目录，包括回收站里的，返回原来的值。
func (a *App) muxSetUserDataDirs(dirs map[string]string) (map[string]string, error) {
	previous := make(map[string]string, len(dirs))
	if len(dirs) == 0 {
		return previous, nil
	}
	tx, err := a.db.GetConn().Begin()
	if err != nil {
		return nil, fmt.Errorf("保存实例的数据目录失败: %w", err)
	}
	defer tx.Rollback()
	for id, dir := range dirs {
		var old string
		if err := tx.QueryRow(`SELECT user_data_dir FROM browser_profiles WHERE profile_id = ?`, id).Scan(&old); err != nil {
			return nil, fmt.Errorf("读取实例的数据目录失败: %w", err)
		}
		if _, err := tx.Exec(`UPDATE browser_profiles SET user_data_dir = ? WHERE profile_id = ?`, dir, id); err != nil {
			return nil, fmt.Errorf("保存实例的数据目录失败: %w", err)
		}
		previous[id] = old
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("保存实例的数据目录失败: %w", err)
	}
	for id, dir := range dirs {
		if profile := a.browserMgr.Profiles[id]; profile != nil {
			profile.UserDataDir = dir
		}
	}
	return previous, nil
}

// muxMoveProgress 每 0.2 秒报告一次进度。
func (a *App) muxMoveProgress() func(done, total int64) {
	var last time.Time
	return func(done, total int64) {
		if done < total && time.Since(last) < 200*time.Millisecond {
			return
		}
		last = time.Now()
		a.emitRuntimeEvent("data-dir:progress", map[string]any{"done": done, "total": total})
	}
}
