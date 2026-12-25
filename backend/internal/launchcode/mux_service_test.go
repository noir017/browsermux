package launchcode

import (
	"errors"
	"maps"
	"testing"
)

type memoryCodes struct {
	codes      map[string]string
	failUpsert string // 给这个实例存码时失败
}

func (d *memoryCodes) FindProfileId(string) (string, error) { return "", errors.New("没有用到") }
func (d *memoryCodes) FindCode(string) (string, error)      { return "", errors.New("没有用到") }
func (d *memoryCodes) LoadAll() (map[string]string, error)  { return maps.Clone(d.codes), nil }
func (d *memoryCodes) Delete(id string) error               { delete(d.codes, id); return nil }
func (d *memoryCodes) Upsert(id, code string) error {
	if id == d.failUpsert {
		return errors.New("写入失败")
	}
	d.codes[id] = code
	return nil
}

// 码转给别人时保存失败，回收站里的实例和要码的实例都保持原样。
func TestTakeOverFailureKeepsBothCodes(t *testing.T) {
	dao := &memoryCodes{codes: map[string]string{"trashed": "BUYER", "new": "OLDONE"}, failUpsert: "new"}
	service := NewLaunchCodeService(dao)
	if err := service.LoadAll(); err != nil {
		t.Fatal(err)
	}
	service.SetOwnerCheck(func(id string) bool { return id != "trashed" })
	if _, err := service.SetCode("new", "BUYER"); err == nil {
		t.Fatal("保存失败时应该报错")
	}
	if want := (map[string]string{"trashed": "BUYER", "new": "OLDONE"}); !maps.Equal(dao.codes, want) {
		t.Errorf("库里的码变了: %v", dao.codes)
	}
	if owner, err := service.Resolve("OLDONE"); err != nil || owner != "new" {
		t.Errorf("要码的实例丢了原来的码: %q, %v", owner, err)
	}
	if _, err := service.Resolve("BUYER"); err == nil {
		t.Error("回收站里的实例不应该能按码启动")
	}
	service.SetOwnerCheck(nil) // 恢复之后
	if owner, err := service.Resolve("BUYER"); err != nil || owner != "trashed" {
		t.Errorf("回收站里的实例丢了码: %q, %v", owner, err)
	}
	service.SetOwnerCheck(func(id string) bool { return id != "trashed" })
	dao.failUpsert = ""
	if _, err := service.SetCode("new", "BUYER"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Resolve("OLDONE"); err == nil {
		t.Error("换码后旧码应该失效")
	}
}
