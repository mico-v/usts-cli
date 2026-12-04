package jwgl

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/mico-v/usts-cli/internal/domain"
	"github.com/mico-v/usts-cli/internal/infrastructure/httpclient"
)

const selectionIndex = "/xsxk/zzxkyzb_cxZzxkYzbIndex.html?gnmkdm=N253512&layout=default"
const selectionDisplay = "/xsxk/zzxkyzb_cxZzxkYzbDisplay.html?gnmkdm=N253512"
const selectionCourses = "/xsxk/zzxkyzb_cxZzxkYzbPartDisplay.html?gnmkdm=N253512"
const selectionClasses = "/xsxk/zzxkyzbjk_cxJxbWithKchZzxkYzb.html?gnmkdm=N253512"

// Allowlisted fields from the school's first-party zzxkYzb.js request maps.
// Never forward arbitrary page inputs (including passwords/tokens) to endpoints.
var selectionReadFields = strings.Fields(`rwlx xklc xkly bklx_id sfkkjyxdxnxq kzkcgs xqh_id jg_id njdm_id_1 zyh_id_1 gnjkxdnj zyh_id zyfx_id njdm_id bh_id bjgkczxbbjwcx xbm xslbdm mzm xz ccdm xsbj sfkknj sfkkzy kzybkxy sfznkx zdkxms sfkxq bhbcyxkjxb sfkcfx kkbk kkbkdj bklbkcj sfkgbcx sfrxtgkcxd xkkz_xh tykczgxdcs xkxnm xkxqm kklxdm bbhzxjxb zxgbxkkg xkkz_id rlkz cdrlkz rlzlkz xkzgbj txbsfrl xkxskcgskg cxcykclxxskg jxbzcxskg`)

func (c *Client) readSelectionContext(ctx context.Context, blockID string) (selectionContext, error) {
	response, err := c.transport.Get(ctx, selectionIndex, httpclient.EffectRead)
	if err != nil {
		return selectionContext{}, err
	}
	if err := AssertReadableResponse(response, "选课阶段查询"); err != nil {
		return selectionContext{}, err
	}
	page, err := parseSelectionContext(string(response.Body))
	if err != nil || !page.overview.Open || blockID == "" {
		return page, err
	}
	block, ok := page.blocks[blockID]
	if !ok {
		return page, domain.ConfigError("指定板块不属于当前账号可用选课上下文")
	}
	for key, value := range block {
		page.fields[key] = value
	}
	form := url.Values{"xszxzt": {page.fields["xszxzt"]}, "kspage": {"0"}, "jspage": {"0"}}
	for _, key := range []string{"xkkz_id", "kklxdm", "njdm_id", "zyh_id"} {
		form.Set(key, page.fields[key])
	}
	response, err = c.transport.PostForm(ctx, selectionDisplay, form, c.transport.BaseURL()+selectionIndex, httpclient.EffectRead)
	if err != nil {
		return page, err
	}
	if err := AssertReadableResponse(response, "选课板块预检"); err != nil {
		return page, err
	}
	for key, value := range hiddenFields(string(response.Body)) {
		// A fragment cannot switch the caller to a different term or block.
		if key == "xkkz_id" || key == "kklxdm" || key == "xkxnm" || key == "xkxqm" {
			if page.fields[key] != value {
				return page, domain.NewError(domain.CodeProtocolChanged, "选课片段与请求上下文不一致")
			}
		}
		page.fields[key] = value
	}
	if page.fields["isinxksj"] != "1" || page.fields["sfkxk"] != "1" {
		return page, domain.NewError(domain.CodeSelectionUnavailable, "当前板块不在可选时间内或无选课权限")
	}
	return page, nil
}

func selectionForm(page selectionContext) url.Values {
	form := url.Values{}
	for _, key := range selectionReadFields {
		if value, ok := page.fields[key]; ok {
			form.Set(key, value)
		}
	}
	if value, ok := page.fields["jg_id_1"]; ok {
		form.Set("jg_id", value)
	}
	return form
}

func (c *Client) QuerySelection(ctx context.Context) (domain.SelectionOverview, error) {
	var result domain.SelectionOverview
	err := c.withReauth(ctx, httpclient.EffectRead, func() error {
		page, err := c.readSelectionContext(ctx, "")
		result = page.overview
		return err
	})
	return result, err
}

// QuerySelectionPage uses the web client's explicit course-row pagination, not
// the jqGrid protocol. HasMore is conservative; no truncated "all" list is claimed.
func (c *Client) QuerySelectionPage(ctx context.Context, blockID string, pageNumber int) (domain.SelectionPage, error) {
	result := domain.SelectionPage{BlockID: blockID, Page: pageNumber, Items: []domain.SelectableClass{}}
	if blockID == "" || pageNumber < 1 || pageNumber > 100 {
		return result, domain.ConfigError("必须指定板块，页码在 1 到 100 之间")
	}
	err := c.withReauth(ctx, httpclient.EffectRead, func() error {
		page, err := c.readSelectionContext(ctx, blockID)
		if err != nil {
			return err
		}
		if !page.overview.Open {
			return domain.NewError(domain.CodeSelectionUnavailable, page.overview.Message)
		}
		rows, err := c.selectionCourseRows(ctx, page, pageNumber)
		if err != nil {
			return err
		}
		result.Items = []domain.SelectableClass{}
		for _, row := range rows {
			item, err := mapSelectableClass(row)
			if err != nil {
				return err
			}
			result.Items = append(result.Items, item)
			if rowNumber := numberFromAny(row["kcrow"]); rowNumber >= pageNumber*10 {
				result.HasMore = true
			}
		}
		return nil
	})
	return result, err
}

func (c *Client) selectionCourseRows(ctx context.Context, page selectionContext, number int) ([]RawRecord, error) {
	form := selectionForm(page)
	form.Set("kspage", strconv.Itoa((number-1)*10+1))
	form.Set("jspage", strconv.Itoa(number*10))
	response, err := c.transport.PostForm(ctx, selectionCourses, form, c.transport.BaseURL()+selectionIndex, httpclient.EffectRead)
	if err != nil {
		return nil, err
	}
	if err := AssertReadableResponse(response, "可选课程查询"); err != nil {
		return nil, err
	}
	data, err := ParseJSON(response.Body)
	if err != nil {
		return nil, err
	}
	envelope, ok := data.(map[string]any)
	if !ok {
		return nil, domain.NewError(domain.CodeProtocolChanged, "可选课程响应不是对象")
	}
	if StringValue(RawRecord(envelope), "flag") == "0" {
		return nil, domain.NewError(domain.CodeSelectionUnavailable, "服务器拒绝可选课程查询，请到教务网页核对")
	}
	rows, err := RecordArrayStrict(envelope["tmpList"])
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		index, err := strconv.Atoi(StringValue(row, "kcrow"))
		if err != nil || index < (number-1)*10+1 || index > number*10 {
			return nil, domain.NewError(domain.CodeProtocolChanged, "可选课程分页标记缺失或越界，拒绝返回不完整列表")
		}
	}
	return rows, nil
}

func mapSelectableClass(row RawRecord) (domain.SelectableClass, error) {
	id, course := StringValue(row, "jxb_id"), StringValue(row, "kch_id")
	if id == "" || course == "" {
		return domain.SelectableClass{}, domain.NewError(domain.CodeProtocolChanged, "可选教学班缺少课程或教学班 ID")
	}
	teacher := CleanHTML(StringValue(row, "jsmc", "jsxm"))
	if match := teacherPattern.FindStringSubmatch(StringValue(row, "jsxx")); len(match) == 2 {
		teacher = CleanHTML(strings.TrimSpace(match[1]))
	}
	return domain.SelectableClass{
		ID: id, CourseID: course, CourseName: CleanHTML(StringValue(row, "kcmc")),
		Name: CleanHTML(StringValue(row, "jxbmc")), Teacher: teacher,
		Time: CleanHTML(StringValue(row, "sksj")), Place: CleanHTML(StringValue(row, "jxdd")),
		Capacity: selectionInteger(row, "jxbrl"), Selected: selectionInteger(row, "yxzrs"),
	}, nil
}

func selectionInteger(row RawRecord, key string) *int {
	value, err := strconv.Atoi(StringValue(row, key))
	if err != nil || value < 0 {
		return nil
	}
	return &value
}
