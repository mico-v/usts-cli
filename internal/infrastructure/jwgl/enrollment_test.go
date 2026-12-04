package jwgl

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mico-v/usts-cli/internal/application"
	"github.com/mico-v/usts-cli/internal/domain"
	"github.com/mico-v/usts-cli/internal/infrastructure/enrollmentstore"
)

var selectionTarget = domain.SelectionTarget{AcademicYear: "2026", Semester: "3", BlockID: "block", CourseID: "course", ClassID: "class"}

func selectionHidden(fields map[string]string) string {
	var s strings.Builder
	for k, v := range fields {
		fmt.Fprintf(&s, `<input type="hidden" id="%s" value="%s">`, html.EscapeString(k), html.EscapeString(v))
	}
	return s.String()
}
func selectionIndexFixture() string {
	return selectionHidden(map[string]string{"iskxk": "1", "xkxnm": "2026", "xkxqm": "3", "xszxzt": "1"}) + `<a role="tab" onclick="queryCourse(this,'01','block','2026','major','1')">普通选课</a>`
}
func selectionDisplayFixture() map[string]string {
	return map[string]string{"xkkz_id": "block", "kklxdm": "01", "xkxnm": "2026", "xkxqm": "3", "njdm_id": "2026", "zyh_id": "major", "isinxksj": "1", "sfkxk": "1", "sfqzxk": "0", "sfzyxk": "0", "jzxkf": "0", "xksdxjckg": "0", "rwlx": "1", "rlkz": "1", "cdrlkz": "0", "rlzlkz": "0", "xklc": "1", "csrftoken": "fixture-csrf"}
}

type enrollmentHTTPFixture struct {
	selected, selectOnSubmit, dropResponse bool
	mu                                     sync.Mutex
	fields                                 map[string]string
	course                                 map[string]any
	class                                  map[string]any
	conflict                               string
	flag                                   string
	status                                 int
	writes                                 int
	calls                                  []string
	submitted                              url.Values
	csrf                                   string
}

func newEnrollmentHTTPFixture() *enrollmentHTTPFixture {
	return &enrollmentHTTPFixture{fields: selectionDisplayFixture(), course: map[string]any{"kch_id": "course", "jxb_id": "class", "jxbzls": "1", "kcrow": "1", "kcmc": "测试课程", "cxbj": "0", "fxbj": "0", "xxkbj": "0"}, class: map[string]any{"jxb_id": "class", "do_jxb_id": "opaque-action-class", "jxbrl": "40", "yxzrs": "39", "jsxx": "id/测试教师/title", "sksj": "周一", "jxdd": "教室"}, conflict: "1", flag: "1", status: 200}
}
func (f *enrollmentHTTPFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.URL.Path)
	writeJSON := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
	switch {
	case strings.Contains(r.URL.Path, "cxZzxkYzbIndex"):
		fmt.Fprint(w, selectionIndexFixture())
	case strings.Contains(r.URL.Path, "cxZzxkYzbChoosedDisplay"):
		_ = r.ParseForm()
		if r.Form.Get("xkxnm") != "2026" || r.Form.Get("xkxqm") != "3" {
			http.Error(w, "missing selected-list term", 400)
			return
		}
		items := []any{}
		if f.selected {
			items = append(items, map[string]any{"kch_id": "course", "jxb_id": "class", "kcmc": "测试课程"})
		}
		writeJSON(items)
	case strings.Contains(r.URL.Path, "cxZzxkYzbDisplay"):
		_ = r.ParseForm()
		if r.Form.Get("xkkz_id") != "block" || r.Form.Get("kspage") != "0" {
			http.Error(w, "invalid display context", 400)
			return
		}
		fmt.Fprint(w, selectionHidden(f.fields))
	case strings.Contains(r.URL.Path, "cxZzxkYzbPartDisplay"):
		_ = r.ParseForm()
		if r.Form.Get("kspage") != "1" || r.Form.Get("jspage") != "10" || r.Form.Has("csrftoken") {
			http.Error(w, "invalid catalog context", 400)
			return
		}
		writeJSON(map[string]any{"tmpList": []any{f.course}})
	case strings.Contains(r.URL.Path, "cxJxbWithKch"):
		_ = r.ParseForm()
		if r.Form.Get("kch_id") != "course" {
			http.Error(w, "missing course", 400)
			return
		}
		writeJSON([]any{f.class})
	case strings.Contains(r.URL.Path, "cxCtKcZy"):
		_ = r.ParseForm()
		if r.Form.Get("jxb_ids") != "opaque-action-class" {
			http.Error(w, "wrong action id", 400)
			return
		}
		writeJSON(map[string]any{"flag": f.conflict})
	case strings.Contains(r.URL.Path, "xkBcZy"):
		f.writes++
		if f.selectOnSubmit {
			f.selected = true
		}
		if f.dropResponse {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		_ = r.ParseForm()
		f.submitted = r.PostForm
		f.csrf = r.Header.Get("X-CSRFToken")
		w.WriteHeader(f.status)
		writeJSON(map[string]any{"flag": f.flag})
	default:
		http.NotFound(w, r)
	}
}
func fixtureEnrollmentClient(t *testing.T, f *enrollmentHTTPFixture) *Client {
	t.Helper()
	c := testPDFClient(t, f)
	t.Cleanup(c.Close)
	c.MarkAuthenticated("fixture-user")
	return c
}
func TestEnrollmentGatewayPreflightAndSingleUseSubmission(t *testing.T) {
	f := newEnrollmentHTTPFixture()
	c := fixtureEnrollmentClient(t, f)
	offer, err := c.PrepareEnrollment(context.Background(), selectionTarget)
	if err != nil {
		t.Fatal(err)
	}
	if !offer.Ready || offer.Handle == "" || offer.Class.Teacher != "测试教师" || *offer.Class.Capacity != 40 || f.writes != 0 {
		t.Fatalf("%+v", offer)
	}
	encoded, _ := json.Marshal(offer)
	if strings.Contains(string(encoded), offer.Handle) || strings.Contains(string(encoded), "csrf") {
		t.Fatal("opaque credential leaked")
	}
	r, err := c.SubmitEnrollment(context.Background(), offer)
	if err != nil || !r.Accepted {
		t.Fatal(r, err)
	}
	f.mu.Lock()
	form, csrf, writes := f.submitted, f.csrf, f.writes
	f.mu.Unlock()
	for key, want := range map[string]string{"jxb_ids": "opaque-action-class", "kch_id": "course", "qz": "0", "jcxx_id": "", "sxbj": "1", "xkkz_id": "block", "xkxnm": "2026", "xkxqm": "3", "csrftoken": "fixture-csrf"} {
		if form.Get(key) != want {
			t.Errorf("%s=%q want %q", key, form.Get(key), want)
		}
	}
	if csrf != "fixture-csrf" || writes != 1 {
		t.Fatal(csrf, writes)
	}
	if _, err = c.SubmitEnrollment(context.Background(), offer); err == nil {
		t.Fatal("offer reused")
	}
	if f.writes != 1 {
		t.Fatal("duplicate write")
	}
}
func TestEnrollmentPreflightFailsClosed(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*enrollmentHTTPFixture)
	}{
		{"weighted", func(f *enrollmentHTTPFixture) { f.fields["sfqzxk"] = "1" }},
		{"unknown workflow", func(f *enrollmentHTTPFixture) { delete(f.fields, "sfzyxk") }},
		{"books", func(f *enrollmentHTTPFixture) { f.fields["jzxkf"] = "1" }},
		{"confirmation", func(f *enrollmentHTTPFixture) { f.fields["xkpksjctqrkg"] = "1" }},
		{"closed time", func(f *enrollmentHTTPFixture) { f.fields["isinxksj"] = "0" }},
		{"wrong block", func(f *enrollmentHTTPFixture) { f.fields["xkkz_id"] = "other" }},
		{"wrong term", func(f *enrollmentHTTPFixture) { f.fields["xkxqm"] = "12" }},
		{"child classes", func(f *enrollmentHTTPFixture) { f.course["jxbzls"] = "2" }},
		{"prerequisite", func(f *enrollmentHTTPFixture) { f.course["xxkbj"] = "1" }},
		{"missing pagination", func(f *enrollmentHTTPFixture) { delete(f.course, "kcrow") }},
		{"wrong action", func(f *enrollmentHTTPFixture) { delete(f.class, "do_jxb_id") }},
		{"wrong course", func(f *enrollmentHTTPFixture) { f.class["kch_id"] = "other" }},
		{"missing capacity", func(f *enrollmentHTTPFixture) { delete(f.class, "jxbrl") }},
		{"negative capacity", func(f *enrollmentHTTPFixture) { f.class["jxbrl"] = "-1" }},
		{"conflict", func(f *enrollmentHTTPFixture) { f.conflict = "2" }},
		{"unknown conflict", func(f *enrollmentHTTPFixture) { f.conflict = "new" }},
		{"missing submit context", func(f *enrollmentHTTPFixture) { delete(f.fields, "xklc") }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			f := newEnrollmentHTTPFixture()
			tt.mutate(f)
			c := fixtureEnrollmentClient(t, f)
			o, err := c.PrepareEnrollment(context.Background(), selectionTarget)
			if err == nil || o.Ready || f.writes != 0 {
				t.Fatalf("%+v %v writes=%d", o, err, f.writes)
			}
		})
	}
}
func TestEnrollmentFullIsReadOnly(t *testing.T) {
	f := newEnrollmentHTTPFixture()
	f.class["yxzrs"] = "40"
	c := fixtureEnrollmentClient(t, f)
	o, err := c.PrepareEnrollment(context.Background(), selectionTarget)
	if err != nil || o.Ready || o.Handle != "" || o.Reason == "" || f.writes != 0 {
		t.Fatal(o, err)
	}
}
func TestEnrollmentOfferExpirySessionAndTargetBinding(t *testing.T) {
	for _, kind := range []string{"expired", "logout", "account", "target", "fabricated"} {
		t.Run(kind, func(t *testing.T) {
			f := newEnrollmentHTTPFixture()
			c := fixtureEnrollmentClient(t, f)
			o, err := c.PrepareEnrollment(context.Background(), selectionTarget)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "expired":
				c.mu.Lock()
				p := c.offers[o.Handle]
				p.created = time.Now().Add(-time.Minute)
				c.offers[o.Handle] = p
				c.mu.Unlock()
			case "logout":
				if _, err := c.Logout(); err != nil {
					t.Fatal(err)
				}
			case "account":
				c.MarkAuthenticated("another-user")
			case "target":
				o.Target.CourseID = "other"
			case "fabricated":
				o.Handle = "fake"
			}
			if _, err := c.SubmitEnrollment(context.Background(), o); err == nil || f.writes != 0 {
				t.Fatal("invalid offer submitted", err)
			}
		})
	}
}
func TestEnrollmentSubmissionFlagsAndNoRetry(t *testing.T) {
	for _, flag := range []string{"1", "3", "6", "-1", "0", "2", "unexpected"} {
		t.Run(flag, func(t *testing.T) {
			f := newEnrollmentHTTPFixture()
			f.flag = flag
			c := fixtureEnrollmentClient(t, f)
			o, err := c.PrepareEnrollment(context.Background(), selectionTarget)
			if err != nil {
				t.Fatal(err)
			}
			r, err := c.SubmitEnrollment(context.Background(), o)
			if flag == "unexpected" {
				if err == nil {
					t.Fatal("unknown flag accepted")
				}
			} else if err != nil || r.Accepted != (flag == "1" || flag == "3" || flag == "6") || r.Rejected == r.Accepted {
				t.Fatal(r, err)
			}
			if f.writes != 1 {
				t.Fatal("write retried", f.writes)
			}
		})
	}
	for _, status := range []int{http.StatusServiceUnavailable, 901} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			f := newEnrollmentHTTPFixture()
			f.status = status
			c := fixtureEnrollmentClient(t, f)
			o, err := c.PrepareEnrollment(context.Background(), selectionTarget)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = c.SubmitEnrollment(context.Background(), o); err == nil || f.writes != 1 {
				t.Fatal("mutation reauthenticated/retried", err, f.writes)
			}
		})
	}
}

func TestBoundEnrollmentRejectsAccountChanges(t *testing.T) {
	f := newEnrollmentHTTPFixture()
	c := fixtureEnrollmentClient(t, f)
	gateway, scope, err := c.BindEnrollment()
	if err != nil || scope == "" {
		t.Fatal(scope, err)
	}
	offer, err := gateway.PrepareEnrollment(context.Background(), selectionTarget)
	if err != nil {
		t.Fatal(err)
	}
	c.MarkAuthenticated("other-account")
	if _, err := gateway.PrepareEnrollment(context.Background(), selectionTarget); err == nil {
		t.Fatal("scope switched")
	}
	if _, err := gateway.HasSelectedClass(context.Background(), selectionTarget); err == nil {
		t.Fatal("scope switched")
	}
	if _, err := gateway.SubmitEnrollment(context.Background(), offer); err == nil || f.writes != 0 {
		t.Fatal("scope switched submission")
	}
}

func TestEnrollmentEndToEndLostResponseAndRestart(t *testing.T) {
	for _, serverCommitted := range []bool{false, true} {
		t.Run(fmt.Sprint(serverCommitted), func(t *testing.T) {
			f := newEnrollmentHTTPFixture()
			f.selectOnSubmit = serverCommitted
			f.dropResponse = true
			c := fixtureEnrollmentClient(t, f)
			gateway, scope, err := c.BindEnrollment()
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(t.TempDir(), "enrollment")
			store := enrollmentstore.Store{Directory: dir, Scope: scope}
			options := application.EnrollmentOptions{Target: selectionTarget, Confirm: true}
			r, err := application.Enroll(context.Background(), gateway, store, options)
			if serverCommitted {
				if err != nil || r.State != domain.EnrollmentConfirmed {
					t.Fatal(r, err)
				}
			} else {
				if err == nil || r.State != domain.EnrollmentUnknown {
					t.Fatal(r, err)
				}
			}
			// Simulate a new process/client reading the same durable journal. A fresh
			// client cannot blindly repeat even when the first HTTP response was lost.
			c.Close()
			c2, err := NewClient(c.transport.BaseURL(), ClientOptions{Launch: map[string]string{"USTS_ALLOW_CUSTOM_HOST": "1", "USTS_ALLOW_INSECURE_HTTP": "1", "USTS_STATE_DIR": t.TempDir()}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(c2.Close)
			c2.MarkAuthenticated("fixture-user")
			g2, nextScope, err := c2.BindEnrollment()
			if nextScope != scope {
				t.Fatal("journal origin changed")
			}
			if err != nil {
				t.Fatal(err)
			}
			r, err = application.Enroll(context.Background(), g2, enrollmentstore.Store{Directory: dir, Scope: scope}, options)
			if serverCommitted {
				if err != nil || r.State != domain.EnrollmentConfirmed {
					t.Fatal(r, err)
				}
			} else {
				if err == nil || r.State != domain.EnrollmentUnknown {
					t.Fatal(r, err)
				}
			}
			f.mu.Lock()
			writes := f.writes
			f.mu.Unlock()
			if writes != 1 {
				t.Fatalf("lost response replayed: %d writes", writes)
			}
		})
	}
}

func TestCookieInjectionCannotInheritEnrollmentIdentity(t *testing.T) {
	f := newEnrollmentHTTPFixture()
	c := fixtureEnrollmentClient(t, f)
	offer, err := c.PrepareEnrollment(context.Background(), selectionTarget)
	if err != nil {
		t.Fatal(err)
	}
	c.SetCookies("session=different-fixture")
	if _, err := c.EnrollmentScope(); err == nil {
		t.Fatal("injected cookie inherited prior account")
	}
	if _, err := c.SubmitEnrollment(context.Background(), offer); err == nil || f.writes != 0 {
		t.Fatal("injected session reused old enrollment offer")
	}
	c.MarkAuthenticated("") // A failed profile probe must not restore old identity.
	if _, err := c.EnrollmentScope(); err == nil {
		t.Fatal("empty profile identity inherited prior account")
	}
	c.MarkAuthenticated("new-fixture-user")
	if _, err := c.EnrollmentScope(); err != nil {
		t.Fatal(err)
	}
}
