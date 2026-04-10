package xiaohongshu

import (
	"context"

	"github.com/go-rod/rod"
)

type publishProgressReporterKey struct{}

// PublishProgressEvent 表示发布流程中的关键进度事件。
type PublishProgressEvent struct {
	Step              string         `json:"step"`
	Message           string         `json:"message"`
	Meta              map[string]any `json:"meta,omitempty"`
	CaptureScreenshot bool           `json:"capture_screenshot,omitempty"`
}

// PublishProgressReporter 在关键步骤触发时由调用方接收进度事件。
type PublishProgressReporter func(page *rod.Page, event PublishProgressEvent)

// WithPublishProgressReporter 将发布进度回调注入上下文。
func WithPublishProgressReporter(ctx context.Context, reporter PublishProgressReporter) context.Context {
	if reporter == nil {
		return ctx
	}
	return context.WithValue(ctx, publishProgressReporterKey{}, reporter)
}

func publishProgressReporterFromContext(ctx context.Context) PublishProgressReporter {
	if ctx == nil {
		return nil
	}

	reporter, _ := ctx.Value(publishProgressReporterKey{}).(PublishProgressReporter)
	return reporter
}

func reportPublishProgress(ctx context.Context, page *rod.Page, step, message string, captureScreenshot bool, meta map[string]any) {
	reporter := publishProgressReporterFromContext(ctx)
	if reporter == nil {
		return
	}

	defer func() {
		if recover() != nil {
			// 进度回调失败不应影响真实发布流程。
		}
	}()

	reporter(page, PublishProgressEvent{
		Step:              step,
		Message:           message,
		Meta:              meta,
		CaptureScreenshot: captureScreenshot,
	})
}

// ReportPublishProgress 允许包外代码通过同一上下文上报发布阶段进度。
func ReportPublishProgress(ctx context.Context, page *rod.Page, step, message string, captureScreenshot bool, meta map[string]any) {
	reportPublishProgress(ctx, page, step, message, captureScreenshot, meta)
}
