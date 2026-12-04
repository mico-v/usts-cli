package jwgl

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/url"
	"time"

	"github.com/mico-v/usts-cli/internal/domain"
	"github.com/mico-v/usts-cli/internal/infrastructure/httpclient"
)

const enrollmentSubmit = "/xsxk/zzxkyzbjk_xkBcZyZzxkYzb.html?gnmkdm=N253512"
const enrollmentConflict = "/xsxk/zzxkyzb_cxCtKcZyZzxkYzb.html?gnmkdm=N253512"

type preparedEnrollment struct {
	target   domain.SelectionTarget
	form     url.Values
	csrf     string
	epoch    uint64
	username string
	created  time.Time
}

func (c *Client) EnrollmentScope() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loggedOut || c.username == "" {
		return "", domain.NewError(domain.CodeAuthentication, "选课必须使用绑定账号的有效会话，请先登录")
	}
	return c.transport.BaseURL() + "\n" + c.username, nil
}

func (c *Client) HasSelectedClass(ctx context.Context, target domain.SelectionTarget) (bool, error) {
	items, err := c.QuerySelectedCourses(ctx, target.AcademicYear, target.Semester)
	if err != nil {
		return false, err
	}
	for _, item := range items {
		if item.ClassID != nil && item.CourseID != nil && *item.ClassID == target.ClassID && *item.CourseID == target.CourseID {
			return true, nil
		}
	}
	return false, nil
}

func (c *Client) PrepareEnrollment(ctx context.Context, target domain.SelectionTarget) (domain.EnrollmentOffer, error) {
	offer := domain.EnrollmentOffer{Target: target}
	if err := target.Validate(); err != nil {
		return offer, err
	}
	err := c.withReauth(ctx, httpclient.EffectRead, func() error {
		var err error
		offer, err = c.prepareEnrollment(ctx, target)
		return err
	})
	return offer, err
}

func (c *Client) prepareEnrollment(ctx context.Context, target domain.SelectionTarget) (domain.EnrollmentOffer, error) {
	offer := domain.EnrollmentOffer{Target: target}
	c.mu.Lock()
	epoch, username := c.logoutEpoch, c.username
	c.mu.Unlock()
	if username == "" {
		return offer, domain.NewError(domain.CodeAuthentication, "选课预检必须绑定登录账号")
	}
	page, err := c.readSelectionContext(ctx, target.BlockID)
	if err != nil {
		return offer, err
	}
	if !page.overview.Open {
		return offer, domain.NewError(domain.CodeSelectionUnavailable, page.overview.Message)
	}
	if page.overview.AcademicYear != target.AcademicYear || page.overview.Semester != target.Semester {
		return offer, domain.ConfigError("目标学期与当前选课轮次不一致")
	}
	// Only the ordinary single-class workflow is supported. Never silently
	// bypass weighted preferences, child classes, books or extra confirmations.
	if page.fields["sfqzxk"] != "0" || page.fields["sfzyxk"] != "0" || page.fields["jzxkf"] != "0" || page.fields["xksdxjckg"] != "0" {
		return offer, domain.NewError(domain.CodeSelectionUnavailable, "当前板块需要志愿/权重、教材或特殊流程，请在教务网页操作")
	}
	for _, key := range []string{"xkpksjctqrkg", "tbtkxqxktskg", "xkwkxkcqjtsqkg", "kxqxktskg"} {
		if page.fields[key] == "1" {
			return offer, domain.NewError(domain.CodeSelectionUnavailable, "当前板块需要额外确认，请在教务网页操作")
		}
	}
	course, err := c.findSelectionClass(ctx, page, target)
	if err != nil {
		return offer, err
	}
	if StringValue(course, "jxbzls") != "1" || StringValue(course, "xxkbj") == "1" {
		return offer, domain.NewError(domain.CodeSelectionUnavailable, "该课程涉及组合教学班或先行课确认，请在教务网页操作")
	}
	form := selectionForm(page)
	form.Set("kch_id", target.CourseID)
	for _, key := range []string{"cxbj", "fxbj"} {
		form.Set(key, StringValue(course, key))
	}
	response, err := c.transport.PostForm(ctx, selectionClasses, form, c.transport.BaseURL()+selectionIndex, httpclient.EffectRead)
	if err != nil {
		return offer, err
	}
	if err := AssertReadableResponse(response, "可选教学班预检"); err != nil {
		return offer, err
	}
	data, err := ParseJSON(response.Body)
	if err != nil {
		return offer, err
	}
	classes, err := RecordArrayStrict(data)
	if err != nil {
		return offer, err
	}
	var class RawRecord
	for _, row := range classes {
		if StringValue(row, "jxb_id") == target.ClassID {
			if id := StringValue(row, "kch_id"); id != "" && id != target.CourseID {
				return offer, domain.NewError(domain.CodeProtocolChanged, "教学班与课程不匹配")
			}
			class = row
			break
		}
	}
	if class == nil || StringValue(class, "do_jxb_id") == "" {
		return offer, domain.NewError(domain.CodeSelectionUnavailable, "指定教学班不在当前可选列表或缺少操作标识")
	}
	class["kch_id"], class["kcmc"] = target.CourseID, StringValue(course, "kcmc")
	offer.Class, err = mapSelectableClass(class)
	if err != nil {
		return offer, err
	}
	if offer.Class.Capacity == nil || offer.Class.Selected == nil {
		return offer, domain.NewError(domain.CodeProtocolChanged, "教学班容量信息不完整，拒绝猜测余量")
	}
	if *offer.Class.Selected >= *offer.Class.Capacity {
		offer.Reason = "该教学班暂无余量；未提交"
		return offer, nil
	}
	// Check conflicts even when the browser would skip the optional prompt.
	conflict := url.Values{"jxb_ids": {StringValue(class, "do_jxb_id")}, "kch_id": {target.CourseID}, "xkxnm": {target.AcademicYear}, "xkxqm": {target.Semester}, "sfyxsksjct": {page.fields["sfyxsksjct"]}}
	response, err = c.transport.PostForm(ctx, enrollmentConflict, conflict, c.transport.BaseURL()+selectionIndex, httpclient.EffectRead)
	if err != nil {
		return offer, err
	}
	if err := AssertReadableResponse(response, "选课冲突预检"); err != nil {
		return offer, err
	}
	data, err = ParseJSON(response.Body)
	if err != nil {
		return offer, err
	}
	check, ok := data.(map[string]any)
	if !ok || StringValue(RawRecord(check), "flag") != "1" {
		return offer, domain.NewError(domain.CodeSelectionUnavailable, "冲突检查未明确通过；不会绕过冲突或额外确认")
	}
	submit := url.Values{}
	for _, key := range []string{"rwlx", "rlkz", "cdrlkz", "rlzlkz", "xkkz_id", "njdm_id", "zyh_id", "kklxdm", "xklc", "xkxnm", "xkxqm"} {
		value, exists := page.fields[key]
		if !exists || value == "" {
			return offer, domain.NewError(domain.CodeProtocolChanged, "选课提交上下文缺少必要字段")
		}
		submit.Set(key, value)
	}
	submit.Set("jxb_ids", StringValue(class, "do_jxb_id"))
	submit.Set("kch_id", target.CourseID)
	submit.Set("kcmc", StringValue(course, "kcmc"))
	submit.Set("cxbj", StringValue(course, "cxbj"))
	submit.Set("xxkbj", StringValue(course, "xxkbj"))
	submit.Set("sxbj", "0")
	for _, key := range []string{"rlkz", "cdrlkz", "rlzlkz"} {
		if page.fields[key] == "1" {
			submit.Set("sxbj", "1")
		}
	}
	submit.Set("qz", "0")
	submit.Set("jcxx_id", "")
	if csrf := page.fields["csrftoken"]; csrf != "" {
		submit.Set("csrftoken", csrf)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.logoutEpoch != epoch || c.username != username || c.loggedOut {
		return offer, domain.NewError(domain.CodeAuthentication, "预检期间会话发生变化，请重新预检")
	}
	if c.offers == nil {
		c.offers = map[string]preparedEnrollment{}
	}
	for key, value := range c.offers {
		if time.Since(value.created) > 30*time.Second || len(c.offers) >= 16 {
			delete(c.offers, key)
		}
	}
	offer.Handle, offer.Ready, offer.Reason = rand.Text(), true, "只读预检通过；提交仍可能被服务端拒绝"
	c.offers[offer.Handle] = preparedEnrollment{target: target, form: submit, csrf: page.fields["csrftoken"], epoch: epoch, username: username, created: time.Now()}
	return offer, nil
}

func (c *Client) findSelectionClass(ctx context.Context, page selectionContext, target domain.SelectionTarget) (RawRecord, error) {
	for number := 1; number <= 100; number++ {
		rows, err := c.selectionCourseRows(ctx, page, number)
		if err != nil {
			return nil, err
		}
		maxRow := 0
		for _, row := range rows {
			if StringValue(row, "kch_id") == target.CourseID && StringValue(row, "jxb_id") == target.ClassID {
				return row, nil
			}
			if current := numberFromAny(row["kcrow"]); current > maxRow {
				maxRow = current
			}
		}
		if len(rows) == 0 || maxRow < number*10 {
			return nil, domain.NewError(domain.CodeSelectionUnavailable, "目标不在当前板块可选课程中")
		}
	}
	return nil, domain.NewError(domain.CodeProtocolChanged, "可选课程超过分页安全上限，请缩小选课目标")
}

func (c *Client) SubmitEnrollment(ctx context.Context, offer domain.EnrollmentOffer) (domain.EnrollmentSubmission, error) {
	c.mu.Lock()
	prepared, ok := c.offers[offer.Handle]
	delete(c.offers, offer.Handle) // Consume before all network operations.
	valid := ok && prepared.target == offer.Target && prepared.epoch == c.logoutEpoch && prepared.username == c.username && !c.loggedOut && time.Since(prepared.created) <= 30*time.Second
	c.mu.Unlock()
	if !valid {
		return domain.EnrollmentSubmission{}, domain.NewError(domain.CodeSelectionUnavailable, "预检凭证过期、已使用或会话已变更；未重发")
	}
	headers := c.transport.FormHeaders(c.transport.BaseURL() + selectionIndex)
	if prepared.csrf != "" {
		headers.Set("X-CSRFToken", prepared.csrf)
	}
	// Deliberately not withReauth: a write is never replayed after login.
	response, err := c.transport.Do(ctx, httpclient.Request{
		Method: http.MethodPost, Target: enrollmentSubmit, Body: []byte(prepared.form.Encode()),
		Header: headers, Effect: httpclient.EffectMutation, NoRetry: true,
	})
	if err != nil {
		return domain.EnrollmentSubmission{}, err
	}
	if err := AssertReadableResponse(response, "选课提交"); err != nil {
		return domain.EnrollmentSubmission{}, err
	}
	data, err := ParseJSON(response.Body)
	if err != nil {
		return domain.EnrollmentSubmission{}, err
	}
	body, ok := data.(map[string]any)
	if !ok {
		return domain.EnrollmentSubmission{}, domain.NewError(domain.CodeProtocolChanged, "选课提交响应形状未知")
	}
	switch StringValue(RawRecord(body), "flag") {
	case "1", "3", "6":
		return domain.EnrollmentSubmission{Accepted: true, Message: "服务器接受提交，仍需核对已选课程"}, nil
	case "-1":
		return domain.EnrollmentSubmission{Rejected: true, Message: "服务器明确拒绝：教学班已无余量"}, nil
	case "0", "2":
		return domain.EnrollmentSubmission{Rejected: true, Message: "服务器明确拒绝：选课条件或时间冲突检查未通过，请在网页核对"}, nil
	default:
		return domain.EnrollmentSubmission{}, domain.NewError(domain.CodeProtocolChanged, "选课结果码未知，必须查询确认，禁止重发")
	}
}
