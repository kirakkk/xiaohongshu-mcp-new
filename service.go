package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/sirupsen/logrus"
	"github.com/xpzouying/headless_browser"
	"github.com/xpzouying/xiaohongshu-mcp/browser"
	"github.com/xpzouying/xiaohongshu-mcp/configs"
	"github.com/xpzouying/xiaohongshu-mcp/cookies"
	"github.com/xpzouying/xiaohongshu-mcp/pkg/downloader"
	"github.com/xpzouying/xiaohongshu-mcp/pkg/xhsutil"
	"github.com/xpzouying/xiaohongshu-mcp/xiaohongshu"
)

// XiaohongshuService 小红书业务服务
type XiaohongshuService struct {
	browserSlots chan struct{}
}

type browserTaskResult[T any] struct {
	value      T
	err        error
	panicValue any
}

// NewXiaohongshuService 创建小红书服务实例
func NewXiaohongshuService() *XiaohongshuService {
	concurrency := configs.GetBrowserTaskConcurrency()
	return &XiaohongshuService{
		browserSlots: make(chan struct{}, concurrency),
	}
}

func (s *XiaohongshuService) acquireBrowserSlot(ctx context.Context, op string) error {
	start := time.Now()

	select {
	case s.browserSlots <- struct{}{}:
		waited := time.Since(start)
		if waited > 100*time.Millisecond {
			logrus.Infof("browser slot acquired after waiting %s: op=%s in_flight=%d/%d", waited, op, len(s.browserSlots), cap(s.browserSlots))
		} else {
			logrus.Debugf("browser slot acquired: op=%s in_flight=%d/%d", op, len(s.browserSlots), cap(s.browserSlots))
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("等待浏览器任务槽位被取消: op=%s err=%w", op, ctx.Err())
	}
}

func (s *XiaohongshuService) releaseBrowserSlot(op string) {
	select {
	case <-s.browserSlots:
		logrus.Debugf("browser slot released: op=%s in_flight=%d/%d", op, len(s.browserSlots), cap(s.browserSlots))
	default:
		logrus.Warnf("browser slot release skipped: op=%s no active slot", op)
	}
}

func (s *XiaohongshuService) withBrowserPage(ctx context.Context, op string, fn func(*rod.Page) error) (err error) {
	_, err = withBrowserPageValue(s, ctx, op, func(page *rod.Page) (struct{}, error) {
		return struct{}{}, fn(page)
	})
	return err
}

func withBrowserPageValue[T any](s *XiaohongshuService, ctx context.Context, op string, fn func(*rod.Page) (T, error)) (result T, err error) {
	xiaohongshu.ReportPublishProgress(ctx, nil, "browser_slot_wait_started", "开始等待浏览器任务槽位", false, map[string]any{
		"op": op,
	})
	if err := s.acquireBrowserSlot(ctx, op); err != nil {
		return result, err
	}
	defer s.releaseBrowserSlot(op)
	xiaohongshu.ReportPublishProgress(ctx, nil, "browser_slot_acquired", "已获取浏览器任务槽位", false, map[string]any{
		"op": op,
	})

	b := newBrowser()
	xiaohongshu.ReportPublishProgress(ctx, nil, "browser_created", "浏览器实例已创建", false, map[string]any{
		"op": op,
	})
	page := b.NewPage()
	xiaohongshu.ReportPublishProgress(ctx, page, "page_created", "浏览器页面已创建", true, map[string]any{
		"op": op,
	})
	cleanup := newBrowserPageCleanup(op, b, page)
	defer cleanup()

	resultCh := make(chan browserTaskResult[T], 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				if cause := cancellationCause(ctx, r); cause != nil {
					logrus.Infof("browser operation canceled: op=%s err=%v", op, cause)
					resultCh <- browserTaskResult[T]{err: cause}
					return
				}

				resultCh <- browserTaskResult[T]{panicValue: r}
			}
		}()

		value, callErr := fn(page)
		resultCh <- browserTaskResult[T]{
			value: value,
			err:   callErr,
		}
	}()

	select {
	case taskResult := <-resultCh:
		if taskResult.panicValue != nil {
			panic(taskResult.panicValue)
		}
		return taskResult.value, taskResult.err
	case <-ctx.Done():
		logrus.Warnf("browser context canceled, forcing cleanup: op=%s err=%v", op, ctx.Err())
		xiaohongshu.ReportPublishProgress(ctx, page, "browser_context_canceled", "浏览器任务上下文已取消，开始强制清理", true, map[string]any{
			"op":    op,
			"error": fmt.Sprintf("%v", ctx.Err()),
		})
		cleanup()

		select {
		case taskResult := <-resultCh:
			if taskResult.panicValue != nil {
				if cause := cancellationCause(ctx, taskResult.panicValue); cause != nil {
					return result, cause
				}
				panic(taskResult.panicValue)
			}

			if cause := cancellationCause(ctx, taskResult.err); cause != nil {
				return result, cause
			}
			if taskResult.err != nil {
				return result, taskResult.err
			}
			return result, ctx.Err()
		case <-time.After(10 * time.Second):
			logrus.Warnf("browser cleanup grace period exceeded after cancellation: op=%s err=%v", op, ctx.Err())
			return result, ctx.Err()
		}
	}
}

func newBrowserPageCleanup(op string, b *headless_browser.Browser, page *rod.Page) func() {
	var once sync.Once

	return func() {
		once.Do(func() {
			safeClosePage(op, page)
			safeCloseBrowser(op, b)
		})
	}
}

func safeClosePage(op string, page *rod.Page) {
	if page == nil {
		return
	}

	defer func() {
		if r := recover(); r != nil {
			logrus.Debugf("panic ignored while closing page: op=%s err=%v", op, r)
		}
	}()

	if err := page.Close(); err != nil {
		logrus.Debugf("page close returned error: op=%s err=%v", op, err)
	}
}

func safeCloseBrowser(op string, b *headless_browser.Browser) {
	if b == nil {
		return
	}

	defer func() {
		if r := recover(); r != nil {
			logrus.Debugf("panic ignored while closing browser: op=%s err=%v", op, r)
		}
	}()

	b.Close()
}

// PublishRequest 发布请求
type PublishRequest struct {
	Title      string   `json:"title" binding:"required"`
	Content    string   `json:"content" binding:"required"`
	Images     []string `json:"images" binding:"required,min=1"`
	Tags       []string `json:"tags,omitempty"`
	ScheduleAt string   `json:"schedule_at,omitempty"` // 定时发布时间，ISO8601格式，为空则立即发布
	IsOriginal bool     `json:"is_original,omitempty"` // 是否声明原创
	Visibility string   `json:"visibility,omitempty"`  // 可见范围: "公开可见"(默认), "仅自己可见", "仅互关好友可见"
	Products   []string `json:"products,omitempty"`    // 商品关键词列表，用于绑定带货商品
}

// LoginStatusResponse 登录状态响应
type LoginStatusResponse struct {
	IsLoggedIn bool   `json:"is_logged_in"`
	Username   string `json:"username,omitempty"`
	Verified   bool   `json:"verified"`
	Source     string `json:"source,omitempty"`
	Message    string `json:"message,omitempty"`
}

// LoginQrcodeResponse 登录扫码二维码
type LoginQrcodeResponse struct {
	Timeout    string `json:"timeout"`
	IsLoggedIn bool   `json:"is_logged_in"`
	Img        string `json:"img,omitempty"`
}

// PublishResponse 发布响应
type PublishResponse struct {
	Title   string `json:"title"`
	Content string `json:"content"`
	Images  int    `json:"images"`
	Status  string `json:"status"`
	PostID  string `json:"post_id,omitempty"`
}

// PublishVideoRequest 发布视频请求（仅支持本地单个视频文件）
type PublishVideoRequest struct {
	Title      string   `json:"title" binding:"required"`
	Content    string   `json:"content" binding:"required"`
	Video      string   `json:"video" binding:"required"`
	Tags       []string `json:"tags,omitempty"`
	ScheduleAt string   `json:"schedule_at,omitempty"` // 定时发布时间，ISO8601格式，为空则立即发布
	Visibility string   `json:"visibility,omitempty"`  // 可见范围: "公开可见"(默认), "仅自己可见", "仅互关好友可见"
	Products   []string `json:"products,omitempty"`    // 商品关键词列表，用于绑定带货商品
}

// PublishVideoResponse 发布视频响应
type PublishVideoResponse struct {
	Title   string `json:"title"`
	Content string `json:"content"`
	Video   string `json:"video"`
	Status  string `json:"status"`
	PostID  string `json:"post_id,omitempty"`
}

// FeedsListResponse Feeds列表响应
type FeedsListResponse struct {
	Feeds []xiaohongshu.Feed `json:"feeds"`
	Count int                `json:"count"`
}

// UserProfileResponse 用户主页响应
type UserProfileResponse struct {
	UserBasicInfo xiaohongshu.UserBasicInfo      `json:"userBasicInfo"`
	Interactions  []xiaohongshu.UserInteractions `json:"interactions"`
	Feeds         []xiaohongshu.Feed             `json:"feeds"`
}

// DeleteCookies 删除 cookies 文件，用于登录重置
func (s *XiaohongshuService) DeleteCookies(ctx context.Context) error {
	cookiePath := cookies.GetCookiesFilePath()
	cookieLoader := cookies.NewLoadCookie(cookiePath)
	return cookieLoader.DeleteCookies()
}

// CheckLoginStatus 检查登录状态
func (s *XiaohongshuService) CheckLoginStatus(ctx context.Context) (*LoginStatusResponse, error) {
	cookiePath := cookies.GetCookiesFilePath()
	if _, err := os.Stat(cookiePath); err != nil {
		if os.IsNotExist(err) {
			return &LoginStatusResponse{
				IsLoggedIn: false,
				Username:   configs.Username,
				Verified:   true,
				Source:     "cookie_file",
				Message:    "cookies 文件不存在，需要重新登录",
			}, nil
		}
		return nil, fmt.Errorf("检查 cookies 文件失败: %w", err)
	}

	checkCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	response, err := withBrowserPageValue(s, checkCtx, "check_login_status", func(page *rod.Page) (*LoginStatusResponse, error) {
		loginAction := xiaohongshu.NewLogin(page)

		isLoggedIn, err := loginAction.CheckLoginStatus(checkCtx)
		if err != nil {
			return nil, err
		}

		response := &LoginStatusResponse{
			IsLoggedIn: isLoggedIn,
			Username:   configs.Username,
			Verified:   true,
			Source:     "browser",
			Message:    "浏览器校验登录状态成功",
		}

		return response, nil
	})
	if err == nil {
		return response, nil
	}

	logrus.Warnf("browser login status check failed, falling back to cookie presence: %v", err)
	return &LoginStatusResponse{
		IsLoggedIn: true,
		Username:   configs.Username,
		Verified:   false,
		Source:     "cookie_file",
		Message:    "浏览器登录态校验超时或失败；已按 cookies 文件存在返回，发布任务会在执行时再次验证",
	}, nil
}

// GetLoginQrcode 获取登录的扫码二维码
func (s *XiaohongshuService) GetLoginQrcode(ctx context.Context) (*LoginQrcodeResponse, error) {
	if err := s.acquireBrowserSlot(ctx, "get_login_qrcode"); err != nil {
		return nil, err
	}

	b := newBrowser()
	page := b.NewPage()

	deferFunc := func() {
		_ = page.Close()
		b.Close()
		s.releaseBrowserSlot("get_login_qrcode")
	}

	loginAction := xiaohongshu.NewLogin(page)

	img, loggedIn, err := loginAction.FetchQrcodeImage(ctx)
	if err != nil || loggedIn {
		defer deferFunc()
	}
	if err != nil {
		return nil, err
	}

	timeout := 4 * time.Minute

	if !loggedIn {
		go func() {
			ctxTimeout, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			defer deferFunc()

			if loginAction.WaitForLogin(ctxTimeout) {
				if er := saveCookies(page); er != nil {
					logrus.Errorf("failed to save cookies: %v", er)
				}
			}
		}()
	}

	return &LoginQrcodeResponse{
		Timeout: func() string {
			if loggedIn {
				return "0s"
			}
			return timeout.String()
		}(),
		Img:        img,
		IsLoggedIn: loggedIn,
	}, nil
}

// PublishContent 发布内容
func (s *XiaohongshuService) PublishContent(ctx context.Context, req *PublishRequest) (*PublishResponse, error) {
	// 验证标题长度（小红书限制：最大20个字）
	if xhsutil.CalcTitleLength(req.Title) > 20 {
		return nil, fmt.Errorf("标题长度超过限制")
	}

	// 处理图片：下载URL图片或使用本地路径
	imagePaths, err := s.processImages(req.Images)
	if err != nil {
		return nil, err
	}

	// 解析定时发布时间
	var scheduleTime *time.Time
	if req.ScheduleAt != "" {
		t, err := time.Parse(time.RFC3339, req.ScheduleAt)
		if err != nil {
			return nil, fmt.Errorf("定时发布时间格式错误，请使用 ISO8601 格式: %v", err)
		}

		// 校验定时发布时间范围：1小时至14天
		now := time.Now()
		minTime := now.Add(1 * time.Hour)
		maxTime := now.Add(14 * 24 * time.Hour)

		if t.Before(minTime) {
			return nil, fmt.Errorf("定时发布时间必须至少在1小时后，当前设置: %s，最早可选: %s",
				t.Format("2006-01-02 15:04"), minTime.Format("2006-01-02 15:04"))
		}
		if t.After(maxTime) {
			return nil, fmt.Errorf("定时发布时间不能超过14天，当前设置: %s，最晚可选: %s",
				t.Format("2006-01-02 15:04"), maxTime.Format("2006-01-02 15:04"))
		}

		scheduleTime = &t
		logrus.Infof("设置定时发布时间: %s", t.Format("2006-01-02 15:04"))
	}

	// 构建发布内容
	content := xiaohongshu.PublishImageContent{
		Title:        req.Title,
		Content:      req.Content,
		Tags:         req.Tags,
		ImagePaths:   imagePaths,
		ScheduleTime: scheduleTime,
		IsOriginal:   req.IsOriginal,
		Visibility:   req.Visibility,
		Products:     req.Products,
	}

	// 执行发布
	if err := s.publishContent(ctx, content); err != nil {
		logrus.Errorf("发布内容失败: title=%s %v", content.Title, err)
		return nil, err
	}

	response := &PublishResponse{
		Title:   req.Title,
		Content: req.Content,
		Images:  len(imagePaths),
		Status:  "发布完成",
	}

	return response, nil
}

// processImages 处理图片列表，支持URL下载和本地路径
func (s *XiaohongshuService) processImages(images []string) ([]string, error) {
	processor := downloader.NewImageProcessor()
	return processor.ProcessImages(images)
}

// publishContent 执行内容发布
func (s *XiaohongshuService) publishContent(ctx context.Context, content xiaohongshu.PublishImageContent) error {
	return s.withBrowserPage(ctx, "publish_content", func(page *rod.Page) error {
		action, err := xiaohongshu.NewPublishImageAction(ctx, page)
		if err != nil {
			return err
		}

		return action.Publish(ctx, content)
	})
}

// PublishVideo 发布视频（本地文件）
func (s *XiaohongshuService) PublishVideo(ctx context.Context, req *PublishVideoRequest) (*PublishVideoResponse, error) {
	// 标题长度校验（小红书限制：最大20个字）
	if xhsutil.CalcTitleLength(req.Title) > 20 {
		return nil, fmt.Errorf("标题长度超过限制")
	}

	// 本地视频文件校验
	if req.Video == "" {
		return nil, fmt.Errorf("必须提供本地视频文件")
	}
	if _, err := os.Stat(req.Video); err != nil {
		return nil, fmt.Errorf("视频文件不存在或不可访问: %v", err)
	}

	// 解析定时发布时间
	var scheduleTime *time.Time
	if req.ScheduleAt != "" {
		t, err := time.Parse(time.RFC3339, req.ScheduleAt)
		if err != nil {
			return nil, fmt.Errorf("定时发布时间格式错误，请使用 ISO8601 格式: %v", err)
		}

		// 校验定时发布时间范围：1小时至14天
		now := time.Now()
		minTime := now.Add(1 * time.Hour)
		maxTime := now.Add(14 * 24 * time.Hour)

		if t.Before(minTime) {
			return nil, fmt.Errorf("定时发布时间必须至少在1小时后，当前设置: %s，最早可选: %s",
				t.Format("2006-01-02 15:04"), minTime.Format("2006-01-02 15:04"))
		}
		if t.After(maxTime) {
			return nil, fmt.Errorf("定时发布时间不能超过14天，当前设置: %s，最晚可选: %s",
				t.Format("2006-01-02 15:04"), maxTime.Format("2006-01-02 15:04"))
		}

		scheduleTime = &t
		logrus.Infof("设置定时发布时间: %s", t.Format("2006-01-02 15:04"))
	}

	// 构建发布内容
	content := xiaohongshu.PublishVideoContent{
		Title:        req.Title,
		Content:      req.Content,
		Tags:         req.Tags,
		VideoPath:    req.Video,
		ScheduleTime: scheduleTime,
		Visibility:   req.Visibility,
		Products:     req.Products,
	}

	// 执行发布
	if err := s.publishVideo(ctx, content); err != nil {
		return nil, err
	}

	resp := &PublishVideoResponse{
		Title:   req.Title,
		Content: req.Content,
		Video:   req.Video,
		Status:  "发布完成",
	}
	return resp, nil
}

// publishVideo 执行视频发布
func (s *XiaohongshuService) publishVideo(ctx context.Context, content xiaohongshu.PublishVideoContent) error {
	return s.withBrowserPage(ctx, "publish_video", func(page *rod.Page) error {
		action, err := xiaohongshu.NewPublishVideoAction(ctx, page)
		if err != nil {
			return err
		}

		return action.PublishVideo(ctx, content)
	})
}

// ListFeeds 获取Feeds列表
func (s *XiaohongshuService) ListFeeds(ctx context.Context) (*FeedsListResponse, error) {
	return withBrowserPageValue(s, ctx, "list_feeds", func(page *rod.Page) (*FeedsListResponse, error) {
		action := xiaohongshu.NewFeedsListAction(page)

		feeds, err := action.GetFeedsList(ctx)
		if err != nil {
			logrus.Errorf("获取 Feeds 列表失败: %v", err)
			return nil, err
		}

		response := &FeedsListResponse{
			Feeds: feeds,
			Count: len(feeds),
		}

		return response, nil
	})
}

func (s *XiaohongshuService) SearchFeeds(ctx context.Context, keyword string, filters ...xiaohongshu.FilterOption) (*FeedsListResponse, error) {
	return withBrowserPageValue(s, ctx, "search_feeds", func(page *rod.Page) (*FeedsListResponse, error) {
		action := xiaohongshu.NewSearchAction(page)

		feeds, err := action.Search(ctx, keyword, filters...)
		if err != nil {
			return nil, err
		}

		response := &FeedsListResponse{
			Feeds: feeds,
			Count: len(feeds),
		}

		return response, nil
	})
}

// GetFeedDetail 获取Feed详情
func (s *XiaohongshuService) GetFeedDetail(ctx context.Context, feedID, xsecToken string, loadAllComments bool) (*FeedDetailResponse, error) {
	return s.GetFeedDetailWithConfig(ctx, feedID, xsecToken, loadAllComments, xiaohongshu.DefaultCommentLoadConfig())
}

// GetFeedDetailWithConfig 使用配置获取Feed详情
func (s *XiaohongshuService) GetFeedDetailWithConfig(ctx context.Context, feedID, xsecToken string, loadAllComments bool, config xiaohongshu.CommentLoadConfig) (*FeedDetailResponse, error) {
	return withBrowserPageValue(s, ctx, "get_feed_detail", func(page *rod.Page) (*FeedDetailResponse, error) {
		action := xiaohongshu.NewFeedDetailAction(page)

		result, err := action.GetFeedDetailWithConfig(ctx, feedID, xsecToken, loadAllComments, config)
		if err != nil {
			return nil, err
		}

		response := &FeedDetailResponse{
			FeedID: feedID,
			Data:   result,
		}

		return response, nil
	})
}

// UserProfile 获取用户信息
func (s *XiaohongshuService) UserProfile(ctx context.Context, userID, xsecToken string) (*UserProfileResponse, error) {
	return withBrowserPageValue(s, ctx, "user_profile", func(page *rod.Page) (*UserProfileResponse, error) {
		action := xiaohongshu.NewUserProfileAction(page)

		result, err := action.UserProfile(ctx, userID, xsecToken)
		if err != nil {
			return nil, err
		}
		response := &UserProfileResponse{
			UserBasicInfo: result.UserBasicInfo,
			Interactions:  result.Interactions,
			Feeds:         result.Feeds,
		}

		return response, nil
	})

}

// PostCommentToFeed 发表评论到Feed
func (s *XiaohongshuService) PostCommentToFeed(ctx context.Context, feedID, xsecToken, content string) (*PostCommentResponse, error) {
	return withBrowserPageValue(s, ctx, "post_comment_to_feed", func(page *rod.Page) (*PostCommentResponse, error) {
		action := xiaohongshu.NewCommentFeedAction(page)

		if err := action.PostComment(ctx, feedID, xsecToken, content); err != nil {
			return nil, err
		}

		return &PostCommentResponse{FeedID: feedID, Success: true, Message: "评论发表成功"}, nil
	})
}

// LikeFeed 点赞笔记
func (s *XiaohongshuService) LikeFeed(ctx context.Context, feedID, xsecToken string) (*ActionResult, error) {
	return withBrowserPageValue(s, ctx, "like_feed", func(page *rod.Page) (*ActionResult, error) {
		action := xiaohongshu.NewLikeAction(page)
		if err := action.Like(ctx, feedID, xsecToken); err != nil {
			return nil, err
		}
		return &ActionResult{FeedID: feedID, Success: true, Message: "点赞成功或已点赞"}, nil
	})
}

// UnlikeFeed 取消点赞笔记
func (s *XiaohongshuService) UnlikeFeed(ctx context.Context, feedID, xsecToken string) (*ActionResult, error) {
	return withBrowserPageValue(s, ctx, "unlike_feed", func(page *rod.Page) (*ActionResult, error) {
		action := xiaohongshu.NewLikeAction(page)
		if err := action.Unlike(ctx, feedID, xsecToken); err != nil {
			return nil, err
		}
		return &ActionResult{FeedID: feedID, Success: true, Message: "取消点赞成功或未点赞"}, nil
	})
}

// FavoriteFeed 收藏笔记
func (s *XiaohongshuService) FavoriteFeed(ctx context.Context, feedID, xsecToken string) (*ActionResult, error) {
	return withBrowserPageValue(s, ctx, "favorite_feed", func(page *rod.Page) (*ActionResult, error) {
		action := xiaohongshu.NewFavoriteAction(page)
		if err := action.Favorite(ctx, feedID, xsecToken); err != nil {
			return nil, err
		}
		return &ActionResult{FeedID: feedID, Success: true, Message: "收藏成功或已收藏"}, nil
	})
}

// UnfavoriteFeed 取消收藏笔记
func (s *XiaohongshuService) UnfavoriteFeed(ctx context.Context, feedID, xsecToken string) (*ActionResult, error) {
	return withBrowserPageValue(s, ctx, "unfavorite_feed", func(page *rod.Page) (*ActionResult, error) {
		action := xiaohongshu.NewFavoriteAction(page)
		if err := action.Unfavorite(ctx, feedID, xsecToken); err != nil {
			return nil, err
		}
		return &ActionResult{FeedID: feedID, Success: true, Message: "取消收藏成功或未收藏"}, nil
	})
}

// ReplyCommentToFeed 回复指定评论
func (s *XiaohongshuService) ReplyCommentToFeed(ctx context.Context, feedID, xsecToken, commentID, userID, content string) (*ReplyCommentResponse, error) {
	return withBrowserPageValue(s, ctx, "reply_comment_to_feed", func(page *rod.Page) (*ReplyCommentResponse, error) {
		action := xiaohongshu.NewCommentFeedAction(page)

		if err := action.ReplyToComment(ctx, feedID, xsecToken, commentID, userID, content); err != nil {
			return nil, err
		}

		return &ReplyCommentResponse{
			FeedID:          feedID,
			TargetCommentID: commentID,
			TargetUserID:    userID,
			Success:         true,
			Message:         "评论回复成功",
		}, nil
	})
}

func newBrowser() *headless_browser.Browser {
	return browser.NewBrowser(configs.IsHeadless(), browser.WithBinPath(configs.GetBinPath()))
}

func saveCookies(page *rod.Page) error {
	cks, err := page.Browser().GetCookies()
	if err != nil {
		return err
	}

	data, err := json.Marshal(cks)
	if err != nil {
		return err
	}

	cookieLoader := cookies.NewLoadCookie(cookies.GetCookiesFilePath())
	return cookieLoader.SaveCookies(data)
}

// GetMyProfile 获取当前登录用户的个人信息
func (s *XiaohongshuService) GetMyProfile(ctx context.Context) (*UserProfileResponse, error) {
	var result *xiaohongshu.UserProfileResponse
	var err error

	err = s.withBrowserPage(ctx, "get_my_profile", func(page *rod.Page) error {
		action := xiaohongshu.NewUserProfileAction(page)
		result, err = action.GetMyProfileViaSidebar(ctx)
		return err
	})

	if err != nil {
		return nil, err
	}

	response := &UserProfileResponse{
		UserBasicInfo: result.UserBasicInfo,
		Interactions:  result.Interactions,
		Feeds:         result.Feeds,
	}

	return response, nil
}
