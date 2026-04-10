package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/sirupsen/logrus"
	"github.com/xpzouying/xiaohongshu-mcp/cookies"
	"github.com/xpzouying/xiaohongshu-mcp/xiaohongshu"
)

const (
	defaultPublishTaskMaxAttempts     = 2
	defaultPublishTaskEventLimit      = 80
	defaultPublishTaskScreenshotLimit = 24
	defaultPublishTaskListLimit       = 10
	maxPublishTaskListLimit           = 50
	defaultPublishTaskEventTail       = 20
	maxPublishTaskEventTail           = 60
	defaultPublishVerifyTimeout       = 120 * time.Second
	defaultPublishVerifyInterval      = 5 * time.Second
	publishTaskWorkerQueueSize        = 64
)

type PublishTaskType string

const (
	publishTaskTypeImage PublishTaskType = "image"
	publishTaskTypeVideo PublishTaskType = "video"
)

type PublishTaskStatus string

const (
	publishTaskStatusQueued       PublishTaskStatus = "queued"
	publishTaskStatusRunning      PublishTaskStatus = "running"
	publishTaskStatusRetrying     PublishTaskStatus = "retrying"
	publishTaskStatusVerifying    PublishTaskStatus = "verifying"
	publishTaskStatusPublished    PublishTaskStatus = "published"
	publishTaskStatusScheduled    PublishTaskStatus = "scheduled"
	publishTaskStatusFailed       PublishTaskStatus = "failed"
	publishTaskStatusManualReview PublishTaskStatus = "manual_review"
)

type publishTaskRunMode string

const (
	publishTaskRunModePublish    publishTaskRunMode = "publish"
	publishTaskRunModeVerifyOnly publishTaskRunMode = "verify_only"
)

type PublishTaskRequestData struct {
	Mode       PublishTaskType `json:"mode"`
	Title      string          `json:"title"`
	Content    string          `json:"content"`
	Images     []string        `json:"images,omitempty"`
	Video      string          `json:"video,omitempty"`
	Tags       []string        `json:"tags,omitempty"`
	ScheduleAt string          `json:"schedule_at,omitempty"`
	IsOriginal bool            `json:"is_original,omitempty"`
	Visibility string          `json:"visibility,omitempty"`
	Products   []string        `json:"products,omitempty"`
}

type PublishTaskEvent struct {
	At             time.Time      `json:"at"`
	Attempt        int            `json:"attempt"`
	Step           string         `json:"step"`
	Message        string         `json:"message"`
	ElapsedMS      int64          `json:"elapsed_ms,omitempty"`
	ScreenshotPath string         `json:"screenshot_path,omitempty"`
	Meta           map[string]any `json:"meta,omitempty"`
}

type PublishTaskRecord struct {
	TaskID                string             `json:"task_id"`
	Type                  PublishTaskType    `json:"type"`
	Status                PublishTaskStatus  `json:"status"`
	Title                 string             `json:"title"`
	ContentPreview        string             `json:"content_preview,omitempty"`
	Request               PublishTaskRequestData `json:"request"`
	CreatedAt             time.Time          `json:"created_at"`
	UpdatedAt             time.Time          `json:"updated_at"`
	StartedAt             *time.Time         `json:"started_at,omitempty"`
	CompletedAt           *time.Time         `json:"completed_at,omitempty"`
	Attempt               int                `json:"attempt"`
	MaxAttempts           int                `json:"max_attempts"`
	Retryable             bool               `json:"retryable"`
	LastStep              string             `json:"last_step,omitempty"`
	LastMessage           string             `json:"last_message,omitempty"`
	Error                 string             `json:"error,omitempty"`
	ErrorClass            string             `json:"error_class,omitempty"`
	NoteID                string             `json:"note_id,omitempty"`
	PostID                string             `json:"post_id,omitempty"`
	XsecToken             string             `json:"xsec_token,omitempty"`
	NoteURL               string             `json:"note_url,omitempty"`
	LatestScreenshotPath  string             `json:"latest_screenshot_path,omitempty"`
	ScreenshotPaths       []string           `json:"screenshot_paths,omitempty"`
	Events                []PublishTaskEvent `json:"events,omitempty"`
	BaselineFeedIDs       []string           `json:"baseline_feed_ids,omitempty"`
	PublishClickedAt      *time.Time         `json:"publish_clicked_at,omitempty"`
	VerificationStartedAt *time.Time         `json:"verification_started_at,omitempty"`
	VerifyPolls           int                `json:"verify_polls,omitempty"`
}

type PublishTaskAcceptedResponse struct {
	TaskID           string            `json:"task_id"`
	Status           PublishTaskStatus `json:"status"`
	Type             PublishTaskType   `json:"type"`
	Message          string            `json:"message"`
	PollAfterSeconds int               `json:"poll_after_seconds"`
	NextTool         string            `json:"next_tool"`
	RecoveryHint     string            `json:"recovery_hint"`
}

type PublishTaskListItem struct {
	TaskID               string            `json:"task_id"`
	Status               PublishTaskStatus `json:"status"`
	Type                 PublishTaskType   `json:"type"`
	Title                string            `json:"title"`
	Attempt              int               `json:"attempt"`
	MaxAttempts          int               `json:"max_attempts"`
	LastStep             string            `json:"last_step,omitempty"`
	LastMessage          string            `json:"last_message,omitempty"`
	CreatedAt            time.Time         `json:"created_at"`
	UpdatedAt            time.Time         `json:"updated_at"`
	CompletedAt          *time.Time        `json:"completed_at,omitempty"`
	NoteID               string            `json:"note_id,omitempty"`
	NoteURL              string            `json:"note_url,omitempty"`
	LatestScreenshotPath string            `json:"latest_screenshot_path,omitempty"`
}

type PublishTaskListResponse struct {
	Limit int                   `json:"limit"`
	Total int                   `json:"total"`
	Items []PublishTaskListItem `json:"items"`
}

type publishTaskQueueItem struct {
	TaskID string
	Mode   publishTaskRunMode
}

type publishReceipt struct {
	NoteID    string
	XsecToken string
	NoteURL   string
	MatchBy   string
}

type PublishTaskManager struct {
	mu             sync.RWMutex
	service        *XiaohongshuService
	taskDir        string
	screenshotRoot string
	tasks          map[string]*PublishTaskRecord
	inQueue        map[string]publishTaskRunMode
	queue          chan publishTaskQueueItem
}

func NewPublishTaskManager(service *XiaohongshuService) (*PublishTaskManager, error) {
	if service == nil {
		return nil, errors.New("publish task manager requires service")
	}

	taskDir := strings.TrimSpace(os.Getenv("XHS_PUBLISH_TASKS_DIR"))
	if taskDir == "" {
		taskDir = filepath.Join(filepath.Dir(cookies.GetCookiesFilePath()), "publish_tasks")
	}

	screenshotRoot := strings.TrimSpace(os.Getenv("XHS_PUBLISH_SCREENSHOTS_DIR"))
	if screenshotRoot == "" {
		screenshotRoot = filepath.Join("/app/images", "xhs-publish")
	}

	if err := os.MkdirAll(taskDir, 0o755); err != nil {
		return nil, fmt.Errorf("create publish task dir: %w", err)
	}
	if err := os.MkdirAll(screenshotRoot, 0o755); err != nil {
		return nil, fmt.Errorf("create publish screenshot dir: %w", err)
	}

	manager := &PublishTaskManager{
		service:        service,
		taskDir:        taskDir,
		screenshotRoot: screenshotRoot,
		tasks:          make(map[string]*PublishTaskRecord),
		inQueue:        make(map[string]publishTaskRunMode),
		queue:          make(chan publishTaskQueueItem, publishTaskWorkerQueueSize),
	}

	if err := manager.loadTasks(); err != nil {
		return nil, err
	}

	go manager.worker()
	manager.recoverActiveTasks()

	return manager, nil
}

func (m *PublishTaskManager) SubmitContentTask(req *PublishRequest) (*PublishTaskAcceptedResponse, error) {
	if req == nil {
		return nil, errors.New("publish request is required")
	}

	now := time.Now()
	record := &PublishTaskRecord{
		TaskID:         newPublishTaskID(),
		Type:           publishTaskTypeImage,
		Status:         publishTaskStatusQueued,
		Title:          strings.TrimSpace(req.Title),
		ContentPreview: truncateText(req.Content, 160),
		Request:        buildTaskRequestFromPublishRequest(req),
		CreatedAt:      now,
		UpdatedAt:      now,
		MaxAttempts:    defaultPublishTaskMaxAttempts,
		Retryable:      true,
		LastStep:       "queued",
		LastMessage:    "发布任务已入队，等待后台执行",
		Events: []PublishTaskEvent{{
			At:      now,
			Attempt: 0,
			Step:    "queued",
			Message: "发布任务已创建并进入队列",
			Meta: map[string]any{
				"type":  publishTaskTypeImage,
				"title": strings.TrimSpace(req.Title),
			},
		}},
	}

	if err := m.storeNewTask(record); err != nil {
		return nil, err
	}

	m.enqueueTask(record.TaskID, publishTaskRunModePublish)
	return m.acceptedResponse(record), nil
}

func (m *PublishTaskManager) SubmitVideoTask(req *PublishVideoRequest) (*PublishTaskAcceptedResponse, error) {
	if req == nil {
		return nil, errors.New("publish video request is required")
	}

	now := time.Now()
	record := &PublishTaskRecord{
		TaskID:         newPublishTaskID(),
		Type:           publishTaskTypeVideo,
		Status:         publishTaskStatusQueued,
		Title:          strings.TrimSpace(req.Title),
		ContentPreview: truncateText(req.Content, 160),
		Request:        buildTaskRequestFromPublishVideoRequest(req),
		CreatedAt:      now,
		UpdatedAt:      now,
		MaxAttempts:    defaultPublishTaskMaxAttempts,
		Retryable:      true,
		LastStep:       "queued",
		LastMessage:    "视频发布任务已入队，等待后台执行",
		Events: []PublishTaskEvent{{
			At:      now,
			Attempt: 0,
			Step:    "queued",
			Message: "视频发布任务已创建并进入队列",
			Meta: map[string]any{
				"type":  publishTaskTypeVideo,
				"title": strings.TrimSpace(req.Title),
			},
		}},
	}

	if err := m.storeNewTask(record); err != nil {
		return nil, err
	}

	m.enqueueTask(record.TaskID, publishTaskRunModePublish)
	return m.acceptedResponse(record), nil
}

func (m *PublishTaskManager) GetTaskStatus(taskID string, eventTail int) (*PublishTaskRecord, bool) {
	task := m.getTask(taskID)
	if task == nil {
		return nil, false
	}

	eventTail = normalizePublishTaskEventTail(eventTail)
	if eventTail > 0 && len(task.Events) > eventTail {
		task.Events = append([]PublishTaskEvent(nil), task.Events[len(task.Events)-eventTail:]...)
	}

	return task, true
}

func (m *PublishTaskManager) ListTasks(status string, limit int) *PublishTaskListResponse {
	limit = normalizePublishTaskListLimit(limit)
	wantStatus := PublishTaskStatus(strings.TrimSpace(status))

	m.mu.RLock()
	items := make([]*PublishTaskRecord, 0, len(m.tasks))
	for _, task := range m.tasks {
		if wantStatus != "" && task.Status != wantStatus {
			continue
		}
		items = append(items, clonePublishTaskRecord(task))
	}
	m.mu.RUnlock()

	sort.Slice(items, func(i, j int) bool {
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})

	total := len(items)
	if len(items) > limit {
		items = items[:limit]
	}

	resp := &PublishTaskListResponse{
		Limit: limit,
		Total: total,
		Items: make([]PublishTaskListItem, 0, len(items)),
	}
	for _, item := range items {
		resp.Items = append(resp.Items, PublishTaskListItem{
			TaskID:               item.TaskID,
			Status:               item.Status,
			Type:                 item.Type,
			Title:                item.Title,
			Attempt:              item.Attempt,
			MaxAttempts:          item.MaxAttempts,
			LastStep:             item.LastStep,
			LastMessage:          item.LastMessage,
			CreatedAt:            item.CreatedAt,
			UpdatedAt:            item.UpdatedAt,
			CompletedAt:          cloneTimePtr(item.CompletedAt),
			NoteID:               item.NoteID,
			NoteURL:              item.NoteURL,
			LatestScreenshotPath: item.LatestScreenshotPath,
		})
	}

	return resp
}

func (m *PublishTaskManager) worker() {
	for item := range m.queue {
		m.mu.Lock()
		delete(m.inQueue, item.TaskID)
		m.mu.Unlock()

		switch item.Mode {
		case publishTaskRunModeVerifyOnly:
			m.runVerificationOnly(item.TaskID)
		default:
			m.runPublishTask(item.TaskID)
		}
	}
}

func (m *PublishTaskManager) runPublishTask(taskID string) {
	task := m.getTask(taskID)
	if task == nil || isTerminalPublishTaskStatus(task.Status) {
		return
	}

	startedAt := time.Now()
	task = m.updateTask(taskID, func(task *PublishTaskRecord) {
		task.Status = publishTaskStatusRunning
		task.Attempt++
		task.Error = ""
		task.ErrorClass = ""
		task.Retryable = task.Attempt < task.MaxAttempts
		task.StartedAt = timePtr(startedAt)
		task.CompletedAt = nil
		task.LastStep = "task_started"
		task.LastMessage = "后台开始执行发布任务"
	})
	if task == nil {
		return
	}

	m.emitTaskEvent(taskID, task.Attempt, startedAt, "task_started", "后台开始执行发布任务", false, nil, map[string]any{
		"type": task.Type,
	})

	taskCtx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	taskCtx = xiaohongshu.WithPublishProgressReporter(taskCtx, m.makeProgressReporter(taskID, task.Attempt, startedAt))

	baselineFeedIDs := m.captureBaseline(taskID, task.Attempt, startedAt)
	m.updateTask(taskID, func(task *PublishTaskRecord) {
		task.BaselineFeedIDs = append([]string(nil), baselineFeedIDs...)
	})

	var publishErr error
	switch task.Type {
	case publishTaskTypeVideo:
		_, publishErr = m.service.PublishVideo(taskCtx, buildPublishVideoRequestFromTask(task.Request))
	default:
		_, publishErr = m.service.PublishContent(taskCtx, buildPublishRequestFromTask(task.Request))
	}

	if publishErr != nil {
		m.handlePublishError(taskID, task.Attempt, startedAt, task.Request, baselineFeedIDs, publishErr)
		return
	}

	if task.Request.ScheduleAt != "" {
		m.finalizeScheduledTask(taskID, task.Attempt, startedAt, baselineFeedIDs, nil)
		return
	}

	m.verifyAndFinalize(taskID, task.Attempt, startedAt, task.Request, baselineFeedIDs, false)
}

func (m *PublishTaskManager) runVerificationOnly(taskID string) {
	task := m.getTask(taskID)
	if task == nil || isTerminalPublishTaskStatus(task.Status) {
		return
	}

	startedAt := time.Now()
	m.emitTaskEvent(taskID, task.Attempt, startedAt, "verification_resumed", "检测到未完成的发布任务，继续执行发布结果核验", false, nil, nil)

	if task.Request.ScheduleAt != "" {
		m.finalizeScheduledTask(taskID, task.Attempt, startedAt, task.BaselineFeedIDs, nil)
		return
	}

	m.verifyAndFinalize(taskID, task.Attempt, startedAt, task.Request, task.BaselineFeedIDs, true)
}

func (m *PublishTaskManager) captureBaseline(taskID string, attempt int, startedAt time.Time) []string {
	m.emitTaskEvent(taskID, attempt, startedAt, "baseline_capture_started", "开始采集发布前主页基线，用于后续 note_id 核验", false, nil, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	profile, err := m.service.GetMyProfile(ctx)
	if err != nil {
		m.emitTaskEvent(taskID, attempt, startedAt, "baseline_capture_failed", fmt.Sprintf("获取发布前主页基线失败: %v", err), false, nil, map[string]any{
			"error_class": classifyPublishTaskError(err),
		})
		return nil
	}

	feedIDs := collectFeedIDs(profile.Feeds)
	m.emitTaskEvent(taskID, attempt, startedAt, "baseline_capture_completed", "发布前主页基线采集完成", false, nil, map[string]any{
		"feeds": len(feedIDs),
	})
	return feedIDs
}

func (m *PublishTaskManager) handlePublishError(taskID string, attempt int, startedAt time.Time, req PublishTaskRequestData, baselineFeedIDs []string, publishErr error) {
	errorClass := classifyPublishTaskError(publishErr)
	clicked := m.taskHasPublishClick(taskID)
	m.updateTask(taskID, func(task *PublishTaskRecord) {
		task.Error = publishErr.Error()
		task.ErrorClass = errorClass
	})

	m.emitTaskEvent(taskID, attempt, startedAt, "publish_failed", fmt.Sprintf("发布流程返回错误: %v", publishErr), false, nil, map[string]any{
		"error_class": errorClass,
		"clicked":     clicked,
	})

	if clicked {
		if req.ScheduleAt != "" {
			m.finalizeScheduledTask(taskID, attempt, startedAt, baselineFeedIDs, publishErr)
			return
		}
		m.verifyAndFinalize(taskID, attempt, startedAt, req, baselineFeedIDs, true)
		return
	}

	current := m.getTask(taskID)
	if current != nil && current.Attempt < current.MaxAttempts {
		backoff := time.Duration(current.Attempt*15) * time.Second
		m.updateTask(taskID, func(task *PublishTaskRecord) {
			task.Status = publishTaskStatusRetrying
			task.Retryable = true
			task.LastStep = "retry_scheduled"
			task.LastMessage = fmt.Sprintf("发布失败，将在 %s 后自动重试", backoff)
		})
		m.emitTaskEvent(taskID, attempt, startedAt, "retry_scheduled", fmt.Sprintf("发布失败，将在 %s 后自动重试", backoff), false, nil, map[string]any{
			"backoff_seconds": int(backoff.Seconds()),
		})
		time.AfterFunc(backoff, func() {
			m.enqueueTask(taskID, publishTaskRunModePublish)
		})
		return
	}

	m.failTask(taskID, publishTaskStatusFailed, "发布失败，且已达到最大重试次数", publishErr)
}

func (m *PublishTaskManager) verifyAndFinalize(taskID string, attempt int, startedAt time.Time, req PublishTaskRequestData, baselineFeedIDs []string, resumed bool) {
	message := "发布动作已完成，开始核验 note_id 回执"
	if resumed {
		message = "继续核验此前未确认完成的发布任务"
	}

	now := time.Now()
	m.updateTask(taskID, func(task *PublishTaskRecord) {
		task.Status = publishTaskStatusVerifying
		task.VerificationStartedAt = timePtr(now)
		task.LastStep = "verification_started"
		task.LastMessage = message
	})
	m.emitTaskEvent(taskID, attempt, startedAt, "verification_started", message, false, nil, nil)

	receipt, verifyErr := m.verifyPublishedReceipt(taskID, attempt, startedAt, req, baselineFeedIDs, defaultPublishVerifyTimeout)
	if verifyErr == nil {
		m.completePublishedTask(taskID, attempt, startedAt, receipt)
		return
	}

	m.finishManualReview(taskID, fmt.Sprintf("已点击发布，但在 %s 内未确认到 note_id，请人工确认是否已发出", defaultPublishVerifyTimeout), verifyErr)
}

func (m *PublishTaskManager) finalizeScheduledTask(taskID string, attempt int, startedAt time.Time, baselineFeedIDs []string, publishErr error) {
	meta := map[string]any{}
	if publishErr != nil {
		meta["source_error"] = publishErr.Error()
	}
	m.emitTaskEvent(taskID, attempt, startedAt, "scheduled_verification_started", "定时发布已提交，尝试补充查询 note_id 回执", false, nil, meta)

	task := m.getTask(taskID)
	if task == nil {
		return
	}

	receipt, verifyErr := m.verifyPublishedReceipt(taskID, attempt, startedAt, task.Request, baselineFeedIDs, 30*time.Second)
	if verifyErr == nil {
		m.completePublishedTask(taskID, attempt, startedAt, receipt)
		return
	}

	now := time.Now()
	m.updateTask(taskID, func(task *PublishTaskRecord) {
		task.Status = publishTaskStatusScheduled
		task.Retryable = false
		task.CompletedAt = timePtr(now)
		task.LastStep = "scheduled_submitted"
		task.LastMessage = "定时发布已提交，但当前无法立即确认 note_id"
		task.Error = ""
		task.ErrorClass = ""
	})
	m.emitTaskEvent(taskID, attempt, startedAt, "scheduled_submitted", "定时发布已提交，但当前无法立即确认 note_id", false, nil, nil)
}

func (m *PublishTaskManager) verifyPublishedReceipt(taskID string, attempt int, startedAt time.Time, req PublishTaskRequestData, baselineFeedIDs []string, timeout time.Duration) (*publishReceipt, error) {
	deadline := time.Now().Add(timeout)
	baselineSet := make(map[string]struct{}, len(baselineFeedIDs))
	for _, feedID := range baselineFeedIDs {
		baselineSet[feedID] = struct{}{}
	}

	var lastErr error
	poll := 0
	for {
		poll++
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		profile, err := m.service.GetMyProfile(ctx)
		cancel()

		if err != nil {
			lastErr = err
			m.updateTask(taskID, func(task *PublishTaskRecord) {
				task.VerifyPolls = poll
			})
			m.emitTaskEvent(taskID, attempt, startedAt, "verification_poll_failed", fmt.Sprintf("第 %d 次核验获取主页失败: %v", poll, err), false, nil, map[string]any{
				"error_class": classifyPublishTaskError(err),
				"poll":        poll,
			})
		} else {
			receipt := matchPublishedReceipt(profile.Feeds, baselineSet, req)
			m.updateTask(taskID, func(task *PublishTaskRecord) {
				task.VerifyPolls = poll
			})
			if receipt != nil {
				m.emitTaskEvent(taskID, attempt, startedAt, "verification_succeeded", "已确认 note_id 回执", false, nil, map[string]any{
					"note_id":  receipt.NoteID,
					"match_by": receipt.MatchBy,
					"poll":     poll,
				})
				return receipt, nil
			}

			m.emitTaskEvent(taskID, attempt, startedAt, "verification_poll_pending", fmt.Sprintf("第 %d 次核验尚未发现新的 note_id", poll), false, nil, map[string]any{
				"poll": poll,
			})
			lastErr = errors.New("publish receipt not found yet")
		}

		if time.Now().After(deadline) {
			break
		}
		time.Sleep(defaultPublishVerifyInterval)
	}

	return nil, lastErr
}

func (m *PublishTaskManager) completePublishedTask(taskID string, attempt int, startedAt time.Time, receipt *publishReceipt) {
	now := time.Now()
	m.updateTask(taskID, func(task *PublishTaskRecord) {
		task.Status = publishTaskStatusPublished
		task.Retryable = false
		task.CompletedAt = timePtr(now)
		task.LastStep = "published"
		task.LastMessage = "已确认发布成功并拿到 note_id 回执"
		task.NoteID = receipt.NoteID
		task.PostID = receipt.NoteID
		task.XsecToken = receipt.XsecToken
		task.NoteURL = receipt.NoteURL
		task.Error = ""
		task.ErrorClass = ""
	})
	m.emitTaskEvent(taskID, attempt, startedAt, "published", "已确认发布成功并拿到 note_id 回执", false, nil, map[string]any{
		"note_id":  receipt.NoteID,
		"note_url": receipt.NoteURL,
		"match_by": receipt.MatchBy,
	})
}

func (m *PublishTaskManager) finishManualReview(taskID string, message string, cause error) {
	now := time.Now()
	m.updateTask(taskID, func(task *PublishTaskRecord) {
		task.Status = publishTaskStatusManualReview
		task.Retryable = false
		task.CompletedAt = timePtr(now)
		task.LastStep = "manual_review"
		task.LastMessage = message
		if cause != nil {
			task.Error = cause.Error()
			task.ErrorClass = classifyPublishTaskError(cause)
		}
	})
}

func (m *PublishTaskManager) failTask(taskID string, status PublishTaskStatus, message string, cause error) {
	now := time.Now()
	m.updateTask(taskID, func(task *PublishTaskRecord) {
		task.Status = status
		task.Retryable = false
		task.CompletedAt = timePtr(now)
		task.LastStep = string(status)
		task.LastMessage = message
		if cause != nil {
			task.Error = cause.Error()
			task.ErrorClass = classifyPublishTaskError(cause)
		}
	})
}

func (m *PublishTaskManager) makeProgressReporter(taskID string, attempt int, startedAt time.Time) xiaohongshu.PublishProgressReporter {
	return func(page *rod.Page, event xiaohongshu.PublishProgressEvent) {
		m.emitTaskEvent(taskID, attempt, startedAt, event.Step, event.Message, event.CaptureScreenshot, page, event.Meta)
	}
}

func (m *PublishTaskManager) emitTaskEvent(taskID string, attempt int, startedAt time.Time, step, message string, captureScreenshot bool, page *rod.Page, meta map[string]any) {
	if strings.TrimSpace(step) == "" {
		step = "progress"
	}
	if strings.TrimSpace(message) == "" {
		message = step
	}

	var screenshotPath string
	if captureScreenshot && page != nil {
		path, err := m.captureScreenshot(taskID, attempt, step, page)
		if err != nil {
			logrus.Warnf("publish task %s screenshot failed at step=%s: %v", taskID, step, err)
		} else {
			screenshotPath = path
		}
	}

	now := time.Now()
	event := PublishTaskEvent{
		At:             now,
		Attempt:        attempt,
		Step:           step,
		Message:        message,
		ScreenshotPath: screenshotPath,
		Meta:           cloneStringAnyMap(meta),
	}
	if !startedAt.IsZero() {
		event.ElapsedMS = time.Since(startedAt).Milliseconds()
	}

	var snapshot *PublishTaskRecord
	m.mu.Lock()
	task := m.tasks[taskID]
	if task != nil {
		task.Events = appendBounded(task.Events, event, defaultPublishTaskEventLimit)
		task.UpdatedAt = now
		task.LastStep = step
		task.LastMessage = message
		if screenshotPath != "" {
			task.ScreenshotPaths = appendBounded(task.ScreenshotPaths, screenshotPath, defaultPublishTaskScreenshotLimit)
			task.LatestScreenshotPath = screenshotPath
		}
		if step == "publish_clicked" && task.PublishClickedAt == nil {
			task.PublishClickedAt = timePtr(now)
		}
		snapshot = clonePublishTaskRecord(task)
	}
	m.mu.Unlock()

	if snapshot != nil {
		if err := m.persistTask(snapshot); err != nil {
			logrus.Warnf("persist publish task %s after event failed: %v", taskID, err)
		}
	}

	logrus.Infof("publish task %s attempt=%d step=%s message=%s", taskID, attempt, step, message)
}

func (m *PublishTaskManager) taskHasPublishClick(taskID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	task := m.tasks[taskID]
	return task != nil && task.PublishClickedAt != nil
}

func (m *PublishTaskManager) enqueueTask(taskID string, mode publishTaskRunMode) {
	m.mu.Lock()
	if _, ok := m.inQueue[taskID]; ok {
		m.mu.Unlock()
		return
	}
	m.inQueue[taskID] = mode
	m.mu.Unlock()

	m.queue <- publishTaskQueueItem{
		TaskID: taskID,
		Mode:   mode,
	}
}

func (m *PublishTaskManager) recoverActiveTasks() {
	m.mu.RLock()
	taskIDs := make([]string, 0, len(m.tasks))
	for taskID := range m.tasks {
		taskIDs = append(taskIDs, taskID)
	}
	m.mu.RUnlock()

	for _, taskID := range taskIDs {
		task := m.getTask(taskID)
		if task == nil || isTerminalPublishTaskStatus(task.Status) {
			continue
		}

		if task.PublishClickedAt != nil {
			m.updateTask(task.TaskID, func(task *PublishTaskRecord) {
				task.Status = publishTaskStatusVerifying
				task.LastStep = "recovering_verification"
				task.LastMessage = "服务重启后恢复发布结果核验"
			})
			m.enqueueTask(task.TaskID, publishTaskRunModeVerifyOnly)
			continue
		}

		m.updateTask(task.TaskID, func(task *PublishTaskRecord) {
			task.Status = publishTaskStatusQueued
			task.LastStep = "recovering_requeue"
			task.LastMessage = "服务重启后重新排队执行发布任务"
		})
		m.enqueueTask(task.TaskID, publishTaskRunModePublish)
	}
}

func (m *PublishTaskManager) acceptedResponse(task *PublishTaskRecord) *PublishTaskAcceptedResponse {
	return &PublishTaskAcceptedResponse{
		TaskID:           task.TaskID,
		Status:           task.Status,
		Type:             task.Type,
		Message:          "发布任务已创建并在后台执行。请持续调用 get_publish_task_status 查询，直到状态变为 published、scheduled、failed 或 manual_review。",
		PollAfterSeconds: int(defaultPublishVerifyInterval.Seconds()),
		NextTool:         "get_publish_task_status",
		RecoveryHint:     "如果当前会话丢失了 task_id，可调用 list_publish_tasks 找回最近任务。",
	}
}

func (m *PublishTaskManager) storeNewTask(task *PublishTaskRecord) error {
	m.mu.Lock()
	m.tasks[task.TaskID] = clonePublishTaskRecord(task)
	m.mu.Unlock()

	return m.persistTask(task)
}

func (m *PublishTaskManager) getTask(taskID string) *PublishTaskRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()

	task := m.tasks[taskID]
	if task == nil {
		return nil
	}
	return clonePublishTaskRecord(task)
}

func (m *PublishTaskManager) updateTask(taskID string, mutate func(*PublishTaskRecord)) *PublishTaskRecord {
	var snapshot *PublishTaskRecord

	m.mu.Lock()
	task := m.tasks[taskID]
	if task != nil {
		mutate(task)
		task.UpdatedAt = time.Now()
		snapshot = clonePublishTaskRecord(task)
	}
	m.mu.Unlock()

	if snapshot != nil {
		if err := m.persistTask(snapshot); err != nil {
			logrus.Warnf("persist publish task %s failed: %v", taskID, err)
		}
	}

	return snapshot
}

func (m *PublishTaskManager) loadTasks() error {
	entries, err := os.ReadDir(m.taskDir)
	if err != nil {
		return fmt.Errorf("read publish task dir: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}

		raw, err := os.ReadFile(filepath.Join(m.taskDir, entry.Name()))
		if err != nil {
			return fmt.Errorf("read publish task file %s: %w", entry.Name(), err)
		}

		var task PublishTaskRecord
		if err := json.Unmarshal(raw, &task); err != nil {
			return fmt.Errorf("decode publish task file %s: %w", entry.Name(), err)
		}
		if task.TaskID == "" {
			continue
		}
		if task.MaxAttempts <= 0 {
			task.MaxAttempts = defaultPublishTaskMaxAttempts
		}
		m.tasks[task.TaskID] = clonePublishTaskRecord(&task)
	}

	return nil
}

func (m *PublishTaskManager) persistTask(task *PublishTaskRecord) error {
	if task == nil {
		return nil
	}

	data, err := json.MarshalIndent(task, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal publish task: %w", err)
	}

	path := filepath.Join(m.taskDir, task.TaskID+".json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write temp publish task file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("rename publish task file: %w", err)
	}
	return nil
}

func (m *PublishTaskManager) captureScreenshot(taskID string, attempt int, step string, page *rod.Page) (string, error) {
	if page == nil {
		return "", nil
	}

	dir := filepath.Join(m.screenshotRoot, taskID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	data, err := page.Screenshot(false, &proto.PageCaptureScreenshot{
		Format: proto.PageCaptureScreenshotFormatPng,
	})
	if err != nil {
		return "", err
	}

	filename := fmt.Sprintf("%02d-%s-%s.png", attempt, sanitizePublishPathSegment(step), time.Now().Format("20060102T150405"))
	path := filepath.Join(dir, filename)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}

	return path, nil
}

func buildTaskRequestFromPublishRequest(req *PublishRequest) PublishTaskRequestData {
	return PublishTaskRequestData{
		Mode:       publishTaskTypeImage,
		Title:      req.Title,
		Content:    req.Content,
		Images:     append([]string(nil), req.Images...),
		Tags:       append([]string(nil), req.Tags...),
		ScheduleAt: req.ScheduleAt,
		IsOriginal: req.IsOriginal,
		Visibility: req.Visibility,
		Products:   append([]string(nil), req.Products...),
	}
}

func buildTaskRequestFromPublishVideoRequest(req *PublishVideoRequest) PublishTaskRequestData {
	return PublishTaskRequestData{
		Mode:       publishTaskTypeVideo,
		Title:      req.Title,
		Content:    req.Content,
		Video:      req.Video,
		Tags:       append([]string(nil), req.Tags...),
		ScheduleAt: req.ScheduleAt,
		Visibility: req.Visibility,
		Products:   append([]string(nil), req.Products...),
	}
}

func buildPublishRequestFromTask(req PublishTaskRequestData) *PublishRequest {
	return &PublishRequest{
		Title:      req.Title,
		Content:    req.Content,
		Images:     append([]string(nil), req.Images...),
		Tags:       append([]string(nil), req.Tags...),
		ScheduleAt: req.ScheduleAt,
		IsOriginal: req.IsOriginal,
		Visibility: req.Visibility,
		Products:   append([]string(nil), req.Products...),
	}
}

func buildPublishVideoRequestFromTask(req PublishTaskRequestData) *PublishVideoRequest {
	return &PublishVideoRequest{
		Title:      req.Title,
		Content:    req.Content,
		Video:      req.Video,
		Tags:       append([]string(nil), req.Tags...),
		ScheduleAt: req.ScheduleAt,
		Visibility: req.Visibility,
		Products:   append([]string(nil), req.Products...),
	}
}

func collectFeedIDs(feeds []xiaohongshu.Feed) []string {
	ids := make([]string, 0, len(feeds))
	for _, feed := range feeds {
		if strings.TrimSpace(feed.ID) == "" {
			continue
		}
		ids = append(ids, feed.ID)
	}
	return ids
}

func matchPublishedReceipt(feeds []xiaohongshu.Feed, baseline map[string]struct{}, req PublishTaskRequestData) *publishReceipt {
	title := normalizePublishTitle(req.Title)
	var fallbackTitleMatch *publishReceipt
	var fallbackNewFeed *publishReceipt

	for _, feed := range feeds {
		feedID := strings.TrimSpace(feed.ID)
		if feedID == "" {
			continue
		}

		receipt := &publishReceipt{
			NoteID:    feedID,
			XsecToken: strings.TrimSpace(feed.XsecToken),
			NoteURL:   buildFeedURL(feedID, strings.TrimSpace(feed.XsecToken)),
		}
		_, existed := baseline[feedID]
		feedTitle := normalizePublishTitle(feed.NoteCard.DisplayTitle)

		if title != "" && feedTitle == title && !existed {
			receipt.MatchBy = "new_feed_exact_title"
			return receipt
		}
		if title != "" && feedTitle == title && fallbackTitleMatch == nil {
			receipt.MatchBy = "exact_title"
			fallbackTitleMatch = receipt
		}
		if !existed && fallbackNewFeed == nil {
			receipt.MatchBy = "new_feed"
			fallbackNewFeed = receipt
		}
	}

	if fallbackTitleMatch != nil {
		return fallbackTitleMatch
	}
	return fallbackNewFeed
}

func buildFeedURL(feedID, xsecToken string) string {
	if feedID == "" {
		return ""
	}
	if xsecToken == "" {
		return fmt.Sprintf("https://www.xiaohongshu.com/explore/%s", feedID)
	}
	return fmt.Sprintf("https://www.xiaohongshu.com/explore/%s?xsec_token=%s&xsec_source=pc_feed", feedID, xsecToken)
}

func clonePublishTaskRecord(src *PublishTaskRecord) *PublishTaskRecord {
	if src == nil {
		return nil
	}

	dst := *src
	dst.StartedAt = cloneTimePtr(src.StartedAt)
	dst.CompletedAt = cloneTimePtr(src.CompletedAt)
	dst.PublishClickedAt = cloneTimePtr(src.PublishClickedAt)
	dst.VerificationStartedAt = cloneTimePtr(src.VerificationStartedAt)
	dst.Request.Images = append([]string(nil), src.Request.Images...)
	dst.Request.Tags = append([]string(nil), src.Request.Tags...)
	dst.Request.Products = append([]string(nil), src.Request.Products...)
	dst.ScreenshotPaths = append([]string(nil), src.ScreenshotPaths...)
	dst.BaselineFeedIDs = append([]string(nil), src.BaselineFeedIDs...)
	if len(src.Events) > 0 {
		dst.Events = make([]PublishTaskEvent, len(src.Events))
		for i, event := range src.Events {
			dst.Events[i] = PublishTaskEvent{
				At:             event.At,
				Attempt:        event.Attempt,
				Step:           event.Step,
				Message:        event.Message,
				ElapsedMS:      event.ElapsedMS,
				ScreenshotPath: event.ScreenshotPath,
				Meta:           cloneStringAnyMap(event.Meta),
			}
		}
	}
	return &dst
}

func cloneTimePtr(src *time.Time) *time.Time {
	if src == nil {
		return nil
	}
	value := *src
	return &value
}

func cloneStringAnyMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]any, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

func appendBounded[T any](items []T, item T, limit int) []T {
	items = append(items, item)
	if limit > 0 && len(items) > limit {
		items = append([]T(nil), items[len(items)-limit:]...)
	}
	return items
}

func normalizePublishTitle(title string) string {
	return strings.TrimSpace(title)
}

func normalizePublishTaskListLimit(limit int) int {
	switch {
	case limit <= 0:
		return defaultPublishTaskListLimit
	case limit > maxPublishTaskListLimit:
		return maxPublishTaskListLimit
	default:
		return limit
	}
}

func normalizePublishTaskEventTail(limit int) int {
	switch {
	case limit <= 0:
		return defaultPublishTaskEventTail
	case limit > maxPublishTaskEventTail:
		return maxPublishTaskEventTail
	default:
		return limit
	}
}

func classifyPublishTaskError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "context_canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	default:
		return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(fmt.Sprintf("%T", err)), "*", ""))
	}
}

func isTerminalPublishTaskStatus(status PublishTaskStatus) bool {
	switch status {
	case publishTaskStatusPublished, publishTaskStatusScheduled, publishTaskStatusFailed, publishTaskStatusManualReview:
		return true
	default:
		return false
	}
}

func newPublishTaskID() string {
	return fmt.Sprintf("xhs-%s", time.Now().Format("20060102T150405.000000000"))
}

func sanitizePublishPathSegment(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return "step"
	}

	replacer := strings.NewReplacer(
		" ", "-",
		"/", "-",
		"\\", "-",
		":", "-",
		"*", "-",
		"?", "-",
		"\"", "-",
		"<", "-",
		">", "-",
		"|", "-",
	)
	value = replacer.Replace(value)
	value = strings.Trim(value, "-.")
	if value == "" {
		return "step"
	}
	return value
}

func timePtr(value time.Time) *time.Time {
	return &value
}
