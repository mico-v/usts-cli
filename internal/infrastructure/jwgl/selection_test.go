package jwgl

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestSelectionPageParsing(t *testing.T) {
	closed, err := parseSelectionContext(selectionHidden(map[string]string{"iskxk": "0"}))
	if err != nil || closed.overview.Open || len(closed.overview.Blocks) != 0 {
		t.Fatal(closed, err)
	}
	open, err := parseSelectionContext(selectionIndexFixture())
	if err != nil || !open.overview.Open || len(open.overview.Blocks) != 1 || open.overview.Blocks[0].ID != "block" {
		t.Fatal(open, err)
	}
	fallback := selectionHidden(map[string]string{"iskxk": "1", "xkxnm": "2026", "xkxqm": "3", "firstXkkzId": "block", "firstKklxdm": "01"})
	if _, err := parseSelectionContext(fallback); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"", `<input type="hidden" id="iskxk" value="other">`, selectionHidden(map[string]string{"iskxk": "1"}), selectionHidden(map[string]string{"iskxk": "1", "xkxnm": "2026", "xkxqm": "3"})} {
		if _, err := parseSelectionContext(s); err == nil {
			t.Fatal("ambiguous context accepted")
		}
	}
}
func TestSelectionClosedAndCatalogPagination(t *testing.T) {
	for _, closed := range []bool{false, true} {
		t.Run(fmt.Sprint(closed), func(t *testing.T) {
			pages := []string{}
			c := testPDFClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.Contains(r.URL.Path, "cxZzxkYzbIndex"):
					if closed {
						fmt.Fprint(w, selectionHidden(map[string]string{"iskxk": "0"}))
					} else {
						fmt.Fprint(w, selectionIndexFixture())
					}
				case strings.Contains(r.URL.Path, "cxZzxkYzbDisplay"):
					fmt.Fprint(w, selectionHidden(selectionDisplayFixture()))
				case strings.Contains(r.URL.Path, "cxZzxkYzbPartDisplay"):
					_ = r.ParseForm()
					pages = append(pages, r.Form.Get("kspage")+":"+r.Form.Get("jspage"))
					start, _ := strconv.Atoi(r.Form.Get("kspage"))
					row := start + 9
					if start > 1 {
						row = start
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"tmpList": []any{map[string]any{"kch_id": "course", "jxb_id": "class", "kcrow": row, "kcmc": "课程"}}})
				default:
					http.Error(w, "unexpected endpoint", 500)
				}
			}))
			defer c.Close()
			overview, err := c.QuerySelection(context.Background())
			if err != nil || overview.Open == closed {
				t.Fatal(overview, err)
			}
			p, err := c.QuerySelectionPage(context.Background(), "block", 1)
			if closed {
				if err == nil || len(pages) > 0 {
					t.Fatal("closed stage queried catalog")
				}
				return
			}
			if err != nil || !p.HasMore || len(p.Items) != 1 {
				t.Fatal(p, err)
			}
			p, err = c.QuerySelectionPage(context.Background(), "block", 2)
			if err != nil || p.HasMore || strings.Join(pages, ",") != "1:10,11:20" {
				t.Fatal(p, err, pages)
			}
		})
	}
}
func TestSelectionRejectsInvalidPaginationBeforeNetwork(t *testing.T) {
	c := testPDFClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("invalid arguments made network request") }))
	defer c.Close()
	for _, page := range []int{0, 101, -1} {
		if _, err := c.QuerySelectionPage(context.Background(), "block", page); err == nil {
			t.Fatal("invalid page")
		}
	}
	if _, err := c.QuerySelectionPage(context.Background(), "", 1); err == nil {
		t.Fatal("empty block")
	}
}
