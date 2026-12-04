package jwgl

import (
	"context"

	"github.com/mico-v/usts-cli/internal/application"
	"github.com/mico-v/usts-cli/internal/domain"
)

// BindEnrollment pins an entire application operation to the journal's account
// identity. Read-only reauthentication must not silently switch the account
// between loading the journal, checking the selected list and submitting.
func (c *Client) BindEnrollment() (application.EnrollmentGateway, string, error) {
	scope, err := c.EnrollmentScope()
	if err != nil {
		return nil, "", err
	}
	return boundEnrollment{client: c, scope: scope}, scope, nil
}

type boundEnrollment struct {
	client *Client
	scope  string
}

func (b boundEnrollment) check() error {
	scope, err := b.client.EnrollmentScope()
	if err != nil {
		return err
	}
	if scope != b.scope {
		return domain.NewError(domain.CodeAuthentication, "选课操作期间登录账号发生变化，已停止；请重新运行并核对账号")
	}
	return nil
}
func (b boundEnrollment) PrepareEnrollment(ctx context.Context, t domain.SelectionTarget) (domain.EnrollmentOffer, error) {
	if err := b.check(); err != nil {
		return domain.EnrollmentOffer{}, err
	}
	offer, err := b.client.PrepareEnrollment(ctx, t)
	if scopeErr := b.check(); scopeErr != nil {
		return domain.EnrollmentOffer{}, scopeErr
	}
	return offer, err
}
func (b boundEnrollment) HasSelectedClass(ctx context.Context, t domain.SelectionTarget) (bool, error) {
	if err := b.check(); err != nil {
		return false, err
	}
	selected, err := b.client.HasSelectedClass(ctx, t)
	if scopeErr := b.check(); scopeErr != nil {
		return false, scopeErr
	}
	return selected, err
}
func (b boundEnrollment) SubmitEnrollment(ctx context.Context, o domain.EnrollmentOffer) (domain.EnrollmentSubmission, error) {
	if err := b.check(); err != nil {
		return domain.EnrollmentSubmission{}, err
	}
	return b.client.SubmitEnrollment(ctx, o)
}
