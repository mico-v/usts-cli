package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"time"

	"github.com/mico-v/usts-cli/internal/application"
	"github.com/mico-v/usts-cli/internal/config"
	"github.com/mico-v/usts-cli/internal/domain"
	"github.com/mico-v/usts-cli/internal/infrastructure/enrollmentstore"
)

type selectionOptions struct {
	CommonOptions
	BlockID string
	Page    int
}

type enrollmentOptions struct {
	CommonOptions
	BlockID  string
	CourseID string
	ClassID  string
	Confirm  bool
	Check    bool
	Wait     time.Duration
	Interval time.Duration
}

func registerEnrollmentCommands() {
	Register(CommandSpec{
		Name: "selection", Summary: "查询当前选课阶段、板块与可选教学班（只读）",
		Help:        "不带参数查看选课阶段和板块。--block-id 列出该板块一页课程及教学班；容量以提交前实时预检为准。非选课期返回明确关闭状态。",
		OptionsHelp: []string{"--block-id <板块ID>  查询板块可选课程", "--page <页码>         课程页码，默认 1，每页 10 门课程"},
		NewOptions:  func() any { return &selectionOptions{Page: 1} },
		Bind: func(fs *flag.FlagSet, options any) {
			o := options.(*selectionOptions)
			fs.StringVar(&o.BlockID, "block-id", "", "选课板块 ID")
			fs.IntVar(&o.Page, "page", 1, "课程页码")
		}, Run: runSelection,
	}, CommandSpec{
		Name: "enroll", Summary: "选课预检 / 显式确认单次提交 / 结果核对",
		Term: true,
		Help: `默认只读预检，不提交。只有 --confirm 才允许一次写入；--check 只核对历史结果。
必须指定准确的板块、课程和单个教学班 ID，以及具体学年学期。
--wait 仅等待余量，不重复提交；遇到验证码、权重志愿、组合教学班、教材或额外确认流程时停止。
结果未知时退出码 7，持久日志阻止跨进程重发；请 --check 或到教务网页核对。
本功能协议来自学校公开脚本，当前非选课期尚无真实写入验收。`,
		OptionsHelp: []string{
			"--block-id <ID>        选课板块 ID", "--course-id <ID>       课程内部 ID", "--class-id <ID>        单个教学班 ID",
			"--confirm              明确授权一次真实选课提交", "--check                只读核对，不提交",
			"--wait <时长>          等待容量，默认 0，最多 30m", "--interval <时长>      轮询间隔，默认 3s，至少 3s",
		},
		NewOptions: func() any { return &enrollmentOptions{} },
		Bind: func(fs *flag.FlagSet, options any) {
			o := options.(*enrollmentOptions)
			fs.StringVar(&o.BlockID, "block-id", "", "选课板块 ID")
			fs.StringVar(&o.CourseID, "course-id", "", "课程内部 ID")
			fs.StringVar(&o.ClassID, "class-id", "", "单个教学班 ID")
			fs.BoolVar(&o.Confirm, "confirm", false, "授权单次真实提交")
			fs.BoolVar(&o.Check, "check", false, "只核对历史结果")
			fs.DurationVar(&o.Wait, "wait", 0, "容量等待时长")
			fs.DurationVar(&o.Interval, "interval", 3*time.Second, "容量轮询间隔")
		}, Run: runEnrollment,
	})
}

func runSelection(ctx context.Context, app *App, options any) error {
	opts := options.(*selectionOptions)
	if opts.Page < 1 || opts.Page > 100 || (opts.BlockID == "" && opts.Page != 1) {
		return domain.ConfigError("课程页码必须在 1 到 100 之间，翻页必须指定板块")
	}
	if err := app.EnsureSession(ctx); err != nil {
		return err
	}
	if opts.BlockID != "" {
		page, err := app.Client.QuerySelectionPage(ctx, opts.BlockID, opts.Page)
		if err != nil {
			return err
		}
		if opts.JSON {
			return WriteEnvelope(app.Out, "selection", page, nil)
		}
		rows := make([][]string, 0, len(page.Items))
		for _, item := range page.Items {
			rows = append(rows, []string{item.CourseName, item.CourseID, item.Name, item.ID, item.Teacher, item.Time})
		}
		WriteTable(app.Out, []string{"课程", "课程ID", "教学班", "教学班ID", "教师", "时间"}, rows, TableOptions{})
		if page.HasMore {
			fmt.Fprintln(app.Out, app.Info("可能还有下一页，请增加 --page；未声称已返回全部课程"))
		}
		return nil
	}
	page, err := app.Client.QuerySelection(ctx)
	if err != nil {
		return err
	}
	if opts.JSON {
		return WriteEnvelope(app.Out, "selection", page, nil)
	}
	fmt.Fprintln(app.Out, app.Info(page.Message))
	rows := make([][]string, 0, len(page.Blocks))
	for _, block := range page.Blocks {
		rows = append(rows, []string{block.Name, block.ID, block.CategoryCode})
	}
	if len(rows) > 0 {
		WriteTable(app.Out, []string{"板块", "板块ID", "类别"}, rows, TableOptions{})
	}
	return nil
}

func runEnrollment(ctx context.Context, app *App, options any) error {
	opts := options.(*enrollmentOptions)
	if opts.Confirm && opts.Check {
		return domain.ConfigError("--confirm 与 --check 不能同时使用")
	}
	if (!opts.Confirm && opts.Wait != 0) || (opts.Check && opts.Wait != 0) {
		return domain.ConfigError("--wait 仅用于 --confirm；默认预检和 --check 不进入等待循环")
	}
	// Do not infer the requested enrollment term from today's date.
	target := domain.SelectionTarget{AcademicYear: opts.XNM, Semester: opts.XQM, BlockID: opts.BlockID, CourseID: opts.CourseID, ClassID: opts.ClassID}
	if err := target.Validate(); err != nil {
		return err
	}
	if opts.Wait < 0 || opts.Wait > 30*time.Minute || opts.Interval < 3*time.Second {
		return domain.ConfigError("--wait 必须在 0 到 30m 之间，--interval 至少 3s")
	}
	if err := app.EnsureSession(ctx); err != nil {
		return err
	}
	gateway, scope, err := app.Client.BindEnrollment()
	if err != nil {
		return err
	}
	var journal application.EnrollmentJournal
	if opts.Confirm || opts.Check {
		journal = enrollmentstore.Store{Directory: filepath.Join(config.StateDirectory(app.Config.Values), "enrollment"), Scope: scope}
	}
	result, err := application.Enroll(ctx, gateway, journal, application.EnrollmentOptions{
		Target: target, Confirm: opts.Confirm, Check: opts.Check, MaxWait: opts.Wait, Interval: opts.Interval,
	})
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return domain.WrapError(domain.CodeRequestTimeout, "选课等待/预检已取消或超时；未自动重发", err)
	}
	if err != nil {
		return err
	}
	if opts.JSON {
		return WriteEnvelope(app.Out, "enroll", result, nil)
	}
	fmt.Fprintln(app.Out, app.Info(result.Message))
	return nil
}
