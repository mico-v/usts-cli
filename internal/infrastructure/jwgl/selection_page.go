package jwgl

import (
	"regexp"
	"strings"

	"github.com/mico-v/usts-cli/internal/domain"
	"golang.org/x/net/html"
)

type selectionContext struct {
	overview domain.SelectionOverview
	fields   map[string]string
	blocks   map[string]map[string]string
}

var selectionTabPattern = regexp.MustCompile(`queryCourse\s*\(\s*this\s*,\s*'([^']*)'\s*,\s*'([^']*)'\s*,\s*'([^']*)'\s*,\s*'([^']*)'\s*,\s*'([^']*)'\s*\)`)

func htmlAttribute(node *html.Node, key string) string {
	for _, attr := range node.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func hiddenFields(source string) map[string]string {
	fields := map[string]string{}
	root := parseHTMLDocument(source)
	if root == nil {
		return fields
	}
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "input" && strings.EqualFold(htmlAttribute(node, "type"), "hidden") {
			key := firstNonEmpty(htmlAttribute(node, "name"), htmlAttribute(node, "id"))
			if key != "" {
				fields[key] = htmlAttribute(node, "value")
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	return fields
}

func parseSelectionContext(source string) (selectionContext, error) {
	ctx := selectionContext{fields: hiddenFields(source), blocks: map[string]map[string]string{}}
	ctx.overview.Blocks = []domain.SelectionBlock{}
	switch ctx.fields["iskxk"] {
	case "0":
		ctx.overview.Message = "当前不属于选课阶段"
		return ctx, nil
	case "1":
		ctx.overview.Open = true
	default:
		return ctx, domain.NewError(domain.CodeProtocolChanged, "选课页面缺少明确的阶段标记")
	}
	ctx.overview.AcademicYear, ctx.overview.Semester = ctx.fields["xkxnm"], ctx.fields["xkxqm"]
	if _, err := domain.ValidateTerm(domain.Term{AcademicYear: ctx.overview.AcademicYear, Semester: ctx.overview.Semester}); err != nil || ctx.overview.Semester == "" {
		return ctx, domain.NewError(domain.CodeProtocolChanged, "选课页面缺少有效学年学期")
	}
	root := parseHTMLDocument(source)
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "a" && htmlAttribute(node, "role") == "tab" {
			match := selectionTabPattern.FindStringSubmatch(htmlAttribute(node, "onclick"))
			if len(match) == 6 && match[1] != "" && match[2] != "" {
				if _, exists := ctx.blocks[match[2]]; !exists {
					ctx.blocks[match[2]] = map[string]string{"kklxdm": match[1], "xkkz_id": match[2], "njdm_id": match[3], "zyh_id": match[4], "xkkz_xh": match[5]}
					ctx.overview.Blocks = append(ctx.overview.Blocks, domain.SelectionBlock{ID: match[2], CategoryCode: match[1], Name: nodeText(node)})
				}
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	if len(ctx.blocks) == 0 && ctx.fields["firstXkkzId"] != "" && ctx.fields["firstKklxdm"] != "" {
		id, category := ctx.fields["firstXkkzId"], ctx.fields["firstKklxdm"]
		ctx.blocks[id] = map[string]string{"xkkz_id": id, "kklxdm": category, "njdm_id": ctx.fields["firstNjdmId"], "zyh_id": ctx.fields["firstZyhId"], "xkkz_xh": ctx.fields["firstXkkzXh"]}
		ctx.overview.Blocks = append(ctx.overview.Blocks, domain.SelectionBlock{ID: id, CategoryCode: category, Name: ctx.fields["firstKklxmc"]})
	}
	if len(ctx.blocks) == 0 {
		return ctx, domain.NewError(domain.CodeProtocolChanged, "选课开放但未解析到可用板块，拒绝猜测上下文")
	}
	ctx.overview.Message = "选课阶段开放；具体板块权限和时间仍需预检"
	return ctx, nil
}
