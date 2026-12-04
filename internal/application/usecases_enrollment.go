package application

import (
	"context"
	"time"

	"github.com/mico-v/usts-cli/internal/domain"
)

type EnrollmentGateway interface {
	PrepareEnrollment(context.Context, domain.SelectionTarget) (domain.EnrollmentOffer, error)
	SubmitEnrollment(context.Context, domain.EnrollmentOffer) (domain.EnrollmentSubmission, error)
	HasSelectedClass(context.Context, domain.SelectionTarget) (bool, error)
}

type EnrollmentJournal interface {
	Acquire(context.Context, domain.SelectionTarget) (EnrollmentLease, error)
}

type EnrollmentLease interface {
	Load() (*domain.EnrollmentResult, error)
	Save(domain.EnrollmentResult) error
	Release()
}

type EnrollmentOptions struct {
	Target   domain.SelectionTarget
	Confirm  bool
	Check    bool
	MaxWait  time.Duration
	Interval time.Duration
	Now      func() time.Time
	Sleep    func(context.Context, time.Duration) error
}

// Enroll performs at most ONE remote submission. Polling waits for capacity,
// never repeats a write, and never treats cancellation as a server rollback.
func Enroll(ctx context.Context, gateway EnrollmentGateway, journal EnrollmentJournal, opts EnrollmentOptions) (domain.EnrollmentResult, error) {
	if err := opts.Target.Validate(); err != nil {
		return domain.EnrollmentResult{}, err
	}
	if opts.Confirm && opts.Check {
		return domain.EnrollmentResult{}, domain.ConfigError("--confirm 和 --check 不能同时使用")
	}
	if opts.MaxWait != 0 && !opts.Confirm {
		return domain.EnrollmentResult{}, domain.ConfigError("等待容量必须显式使用 --confirm")
	}
	if opts.MaxWait < 0 || opts.MaxWait > 30*time.Minute {
		return domain.EnrollmentResult{}, domain.ConfigError("等待时长必须在 0 到 30 分钟之间")
	}
	if opts.Interval == 0 {
		opts.Interval = 3 * time.Second
	}
	if opts.Interval < 3*time.Second {
		return domain.EnrollmentResult{}, domain.ConfigError("容量轮询间隔不能小于 3 秒")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Sleep == nil {
		opts.Sleep = enrollmentSleep
	}
	result := domain.EnrollmentResult{Target: opts.Target, UpdatedAt: opts.Now()}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if !opts.Confirm && !opts.Check {
		offer, err := gateway.PrepareEnrollment(ctx, opts.Target)
		if err != nil {
			return result, err
		}
		if offer.Target != opts.Target || (offer.Ready && offer.Handle == "") {
			return result, domain.NewError(domain.CodeProtocolChanged, "预检目标不一致或提交凭证缺失")
		}
		result.State, result.Message = domain.EnrollmentReady, "只读预检完成；未提交选课"
		if !offer.Ready {
			result.State, result.Message = domain.EnrollmentFull, offer.Reason
		}
		return result, nil
	}
	if journal == nil {
		return result, domain.ConfigError("提交/核对必须使用持久化选课日志")
	}
	lease, err := journal.Acquire(ctx, opts.Target)
	if err != nil {
		return result, err
	}
	defer lease.Release()
	prior, err := lease.Load()
	if err != nil {
		return result, err // Corrupt state must never silently enable a write.
	}
	selected, err := gateway.HasSelectedClass(ctx, opts.Target)
	if err != nil {
		return result, err
	}
	if selected {
		result.State, result.Message = domain.EnrollmentConfirmed, "已选课程中已确认该教学班；未重复提交"
		return result, lease.Save(result)
	}
	if opts.Check && (prior == nil || prior.State == domain.EnrollmentRejected) {
		result.State, result.Message = domain.EnrollmentNotSelected, "已选课程中未找到该教学班，且无待核对的提交记录；未提交"
		return result, nil // A read-only check must not poison future submissions.
	}
	if opts.Check || (prior != nil && (prior.State == domain.EnrollmentSubmitting || prior.State == domain.EnrollmentUnknown || prior.State == domain.EnrollmentConfirmed)) {
		result.State, result.Message = domain.EnrollmentUnknown, "未在已选课程中确认；历史提交可能仍在处理，不会自动重发，请到教务网页核对"
		if err := lease.Save(result); err != nil {
			return result, err
		}
		return result, domain.NewError(domain.CodeEnrollmentUnknown, result.Message)
	}
	if prior != nil && opts.Now().Sub(prior.UpdatedAt) < 30*time.Second {
		return result, domain.NewError(domain.CodeSelectionUnavailable, "同一目标刚刚被拒绝，至少冷却 30 秒再试")
	}
	if opts.MaxWait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.MaxWait)
		defer cancel()
	}
	var offer domain.EnrollmentOffer
	for polls := 0; ; polls++ {
		if polls >= 600 {
			return result, domain.NewError(domain.CodeSelectionUnavailable, "已达到容量轮询次数上限")
		}
		offer, err = gateway.PrepareEnrollment(ctx, opts.Target)
		if err != nil {
			return result, err
		}
		if offer.Ready {
			break
		}
		if opts.MaxWait == 0 {
			return result, domain.NewError(domain.CodeSelectionUnavailable, offer.Reason)
		}
		if err := opts.Sleep(ctx, opts.Interval); err != nil {
			return result, err
		}
	}
	if offer.Target != opts.Target || offer.Handle == "" {
		return result, domain.NewError(domain.CodeProtocolChanged, "预检目标不一致或提交凭证缺失")
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	// fsync/atomic replace must finish BEFORE sending: a crash at any later
	// point leaves an ambiguous durable record and blocks automatic replay.
	result.State, result.Message, result.UpdatedAt = domain.EnrollmentSubmitting, "提交中，结果尚未确认", opts.Now()
	if err := lease.Save(result); err != nil {
		return result, err
	}
	submission, sendErr := gateway.SubmitEnrollment(ctx, offer)
	result.UpdatedAt = opts.Now()
	if sendErr == nil && submission.Rejected && !submission.Accepted {
		result.State, result.Message = domain.EnrollmentRejected, submission.Message
		if err := lease.Save(result); err != nil {
			return result, err
		}
		return result, domain.NewError(domain.CodeEnrollmentRejected, result.Message)
	}
	// Even an affirmative flag is checked against the authoritative selected
	// list. A canceled caller is not detached to do additional network I/O.
	if ctx.Err() == nil {
		selected, err = gateway.HasSelectedClass(ctx, opts.Target)
		if err == nil && selected {
			result.State, result.Message = domain.EnrollmentConfirmed, "已通过已选课程确认选课成功"
			return result, lease.Save(result)
		}
	}
	result.State, result.Message = domain.EnrollmentUnknown, "已尝试提交但无法确认最终状态；不会自动重发，请使用 --check 或到教务网页核对"
	if err := lease.Save(result); err != nil {
		return result, err
	}
	return result, domain.NewError(domain.CodeEnrollmentUnknown, result.Message)
}

func enrollmentSleep(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
