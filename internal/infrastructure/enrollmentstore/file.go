package enrollmentstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mico-v/usts-cli/internal/application"
	"github.com/mico-v/usts-cli/internal/domain"
	"github.com/mico-v/usts-cli/internal/infrastructure/atomicfile"
)

// Store serializes all submissions for one account+origin, including separate
// CLI processes. File names are hashes, never student IDs, tokens or form data.
type Store struct {
	Directory string
	Scope     string
}

type lease struct {
	path   string
	target domain.SelectionTarget
	unlock func()
	once   sync.Once
}

type record struct {
	SchemaVersion int                     `json:"schemaVersion"`
	Result        domain.EnrollmentResult `json:"result"`
}

func hash(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func (s Store) Acquire(ctx context.Context, target domain.SelectionTarget) (application.EnrollmentLease, error) {
	if s.Scope == "" || s.Directory == "" {
		return nil, domain.ConfigError("选课日志必须绑定账号、教务系统和状态目录")
	}
	if err := target.Validate(); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(s.Directory); err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !privateFile(info)) {
		return nil, domain.NewError(domain.CodeFileSystem, "选课日志目录不是普通目录")
	}
	if err := os.MkdirAll(s.Directory, 0o700); err != nil {
		return nil, storageError(err)
	}
	scope := hash([]byte(s.Scope))
	unlock, err := acquireLock(ctx, filepath.Join(s.Directory, scope+".lock"))
	if err != nil {
		if ctx.Err() != nil {
			return nil, domain.WrapError(domain.CodeRequestTimeout, "等待同账号选课任务锁已取消或超时", ctx.Err())
		}
		return nil, storageError(err)
	}
	// A class is the same enrollment even if exposed by another block. Sharing
	// the record prevents changing --block-id from bypassing an ambiguous write.
	identity := target
	identity.BlockID = ""
	encoded, _ := json.Marshal(identity)
	return &lease{path: filepath.Join(s.Directory, scope+"-"+hash(encoded)+".json"), target: target, unlock: unlock}, nil
}

func (l *lease) Release() { l.once.Do(l.unlock) }

func (l *lease) Load() (*domain.EnrollmentResult, error) {
	info, err := os.Lstat(l.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, storageError(err)
	}
	if !info.Mode().IsRegular() || info.Size() > 64*1024 || !privateFile(info) {
		return nil, domain.NewError(domain.CodeFileSystem, "选课日志无效或权限不安全；拒绝自动提交")
	}
	file, err := os.Open(l.path)
	if err != nil {
		return nil, storageError(err)
	}
	defer file.Close()
	var data record
	decoder := json.NewDecoder(io.LimitReader(file, 64*1024+1))
	if err := decoder.Decode(&data); err != nil {
		return nil, storageError(err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, domain.NewError(domain.CodeFileSystem, "选课日志包含额外数据；拒绝自动提交")
	}
	if data.SchemaVersion != 1 || data.Result.Target != l.target || data.Result.UpdatedAt.IsZero() {
		return nil, domain.NewError(domain.CodeFileSystem, "选课日志版本或目标不匹配；拒绝自动提交")
	}
	switch data.Result.State {
	case domain.EnrollmentSubmitting, domain.EnrollmentConfirmed, domain.EnrollmentRejected, domain.EnrollmentUnknown:
		return &data.Result, nil
	default:
		return nil, domain.NewError(domain.CodeFileSystem, "选课日志状态无效；拒绝自动提交")
	}
}

func (l *lease) Save(result domain.EnrollmentResult) error {
	if result.Target != l.target || result.UpdatedAt.IsZero() || !durableState(result.State) {
		return domain.NewError(domain.CodeFileSystem, "拒绝保存目标不匹配的选课日志")
	}
	data, err := json.Marshal(record{SchemaVersion: 1, Result: result})
	if err != nil {
		return storageError(err)
	}
	file, err := os.CreateTemp(filepath.Dir(l.path), ".enrollment-*")
	if err != nil {
		return storageError(err)
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return storageError(err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return storageError(err)
	}
	if err := file.Close(); err != nil {
		return storageError(err)
	}
	if err := atomicfile.Replace(file.Name(), l.path); err != nil {
		return storageError(err)
	}
	if err := syncDirectory(filepath.Dir(l.path)); err != nil {
		return storageError(err)
	}
	return nil
}

func storageError(cause error) error {
	return domain.WrapError(domain.CodeFileSystem, "无法安全读写选课日志；为避免重复提交已停止", cause)
}

func waitForLock(ctx context.Context) error {
	timer := time.NewTimer(20 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func durableState(state domain.EnrollmentState) bool {
	switch state {
	case domain.EnrollmentSubmitting, domain.EnrollmentConfirmed, domain.EnrollmentRejected, domain.EnrollmentUnknown:
		return true
	default:
		return false
	}
}
