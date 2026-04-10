package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/xpzouying/xiaohongshu-mcp/cookies"
	"github.com/xpzouying/xiaohongshu-mcp/xiaohongshu"
)

const (
	outputModeCompact            = "compact"
	outputModeFull               = "full"
	defaultCompactSearchLimit    = 6
	maxCompactSearchLimit        = 10
	defaultCompactCommentPreview = 3
	defaultCompactReplyPreview   = 2
	defaultCompactDescChars      = 900
	defaultCompactCommentChars   = 220
)

// MCP 工具处理函数

// parseVisibility 从 MCP 参数中解析可见范围
func parseVisibility(args map[string]interface{}) string {
	v, ok := args["visibility"]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func parseOutputMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case outputModeFull:
		return outputModeFull
	default:
		return outputModeCompact
	}
}

func normalizeCompactSearchLimit(limit int) int {
	switch {
	case limit <= 0:
		return defaultCompactSearchLimit
	case limit > maxCompactSearchLimit:
		return maxCompactSearchLimit
	default:
		return limit
	}
}

func jsonToolResult(data any) *MCPToolResult {
	jsonData, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: fmt.Sprintf("结果序列化失败: %v", err),
			}},
			IsError: true,
		}
	}

	return &MCPToolResult{
		Content: []MCPContent{{
			Type: "text",
			Text: string(jsonData),
		}},
	}
}

func truncateText(text string, max int) string {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if max <= 0 || len(runes) <= max {
		return text
	}
	return strings.TrimSpace(string(runes[:max])) + "..."
}

func formatUnixTime(ts int64) string {
	if ts <= 0 {
		return ""
	}

	if ts > 1_000_000_000_000 {
		return time.UnixMilli(ts).Format(time.RFC3339)
	}
	return time.Unix(ts, 0).Format(time.RFC3339)
}

func compactAuthor(user xiaohongshu.User) CompactMCPAuthor {
	nickname := user.Nickname
	if nickname == "" {
		nickname = user.NickName
	}
	return CompactMCPAuthor{
		UserID:   user.UserID,
		Nickname: nickname,
	}
}

func compactEngagement(info xiaohongshu.InteractInfo) CompactMCPEngagement {
	return CompactMCPEngagement{
		Likes:       info.LikedCount,
		Comments:    info.CommentCount,
		Collections: info.CollectedCount,
		Shares:      info.SharedCount,
	}
}

func compactSearchItems(result *FeedsListResponse, limit int) []CompactSearchFeedItem {
	if result == nil || len(result.Feeds) == 0 {
		return nil
	}

	items := make([]CompactSearchFeedItem, 0, limit)
	for idx, feed := range result.Feeds {
		if idx >= limit {
			break
		}

		item := CompactSearchFeedItem{
			Rank:       idx + 1,
			FeedID:     feed.ID,
			XsecToken:  feed.XsecToken,
			Title:      strings.TrimSpace(feed.NoteCard.DisplayTitle),
			ModelType:  strings.TrimSpace(feed.ModelType),
			NoteType:   strings.TrimSpace(feed.NoteCard.Type),
			Author:     compactAuthor(feed.NoteCard.User),
			Engagement: compactEngagement(feed.NoteCard.InteractInfo),
			CoverURL:   feed.NoteCard.Cover.URLDefault,
		}

		if item.CoverURL == "" {
			item.CoverURL = feed.NoteCard.Cover.URL
		}

		if feed.NoteCard.Video != nil {
			item.VideoDurationSecond = feed.NoteCard.Video.Capa.Duration
		}

		items = append(items, item)
	}

	return items
}

func extractFeedDetailData(result *FeedDetailResponse) *xiaohongshu.FeedDetailResponse {
	if result == nil || result.Data == nil {
		return nil
	}

	switch v := result.Data.(type) {
	case *xiaohongshu.FeedDetailResponse:
		return v
	case xiaohongshu.FeedDetailResponse:
		return &v
	default:
		return nil
	}
}

func makeFeedURL(feedID, xsecToken string) string {
	if feedID == "" {
		return ""
	}
	if xsecToken == "" {
		return "https://www.xiaohongshu.com/explore/" + feedID
	}
	return fmt.Sprintf("https://www.xiaohongshu.com/explore/%s?xsec_token=%s&xsec_source=pc_feed", feedID, xsecToken)
}

func compactComment(comment xiaohongshu.Comment, replyLimit int) CompactFeedComment {
	preview := CompactFeedComment{
		CommentID:  comment.ID,
		User:       compactAuthor(comment.UserInfo),
		Content:    truncateText(comment.Content, defaultCompactCommentChars),
		LikeCount:  comment.LikeCount,
		CreatedAt:  formatUnixTime(comment.CreateTime),
		IPLocation: comment.IPLocation,
		ReplyCount: comment.SubCommentCount,
		Tags:       comment.ShowTags,
	}

	if replyLimit > 0 && len(comment.SubComments) > 0 {
		replies := make([]CompactFeedComment, 0, replyLimit)
		for idx, reply := range comment.SubComments {
			if idx >= replyLimit {
				break
			}
			replies = append(replies, compactComment(reply, 0))
		}
		preview.RepliesPreview = replies
	}

	return preview
}

func buildCompactSearchFeedsResult(keyword string, result *FeedsListResponse, limit int) *CompactSearchFeedsResult {
	compactLimit := normalizeCompactSearchLimit(limit)

	payload := &CompactSearchFeedsResult{
		OutputMode: outputModeCompact,
		Keyword:    keyword,
		Returned:   0,
		Total:      0,
		Items:      nil,
		RawHint:    "如需完整原始 JSON，请设置 output_mode=full。",
	}

	if result == nil {
		return payload
	}

	payload.Total = result.Count
	if payload.Total < len(result.Feeds) {
		payload.Total = len(result.Feeds)
	}
	payload.Items = compactSearchItems(result, compactLimit)
	payload.Returned = len(payload.Items)
	return payload
}

func buildCompactFeedDetailResult(feedID, xsecToken string, loadAllComments bool, result *FeedDetailResponse) *CompactFeedDetailResult {
	payload := &CompactFeedDetailResult{
		OutputMode:      outputModeCompact,
		Accessible:      true,
		FeedID:          feedID,
		LoadAllComments: loadAllComments,
		CommentsShown:   0,
		CommentsTotal:   0,
		HasMoreComments: false,
		RawHint:         "如需完整原始 JSON，请设置 output_mode=full。",
	}

	detailData := extractFeedDetailData(result)
	payload.Note = CompactFeedNote{
		FeedID:    feedID,
		XsecToken: xsecToken,
		URL:       makeFeedURL(feedID, xsecToken),
	}

	if detailData == nil {
		payload.Accessible = false
		return payload
	}

	note := detailData.Note
	if note.NoteID == "" {
		note.NoteID = feedID
	}
	if note.XsecToken == "" {
		note.XsecToken = xsecToken
	}
	payload.Note = CompactFeedNote{
		FeedID:      note.NoteID,
		XsecToken:   note.XsecToken,
		URL:         makeFeedURL(note.NoteID, note.XsecToken),
		Title:       strings.TrimSpace(note.Title),
		DescPreview: truncateText(note.Desc, defaultCompactDescChars),
		Type:        note.Type,
		PublishedAt: formatUnixTime(note.Time),
		IPLocation:  note.IPLocation,
		Author:      compactAuthor(note.User),
		Engagement:  compactEngagement(note.InteractInfo),
		ImageCount:  len(note.ImageList),
	}

	imageURLs := make([]string, 0, 3)
	for idx, image := range note.ImageList {
		if idx >= 3 {
			break
		}
		if image.URLDefault != "" {
			imageURLs = append(imageURLs, image.URLDefault)
			continue
		}
		if image.URLPre != "" {
			imageURLs = append(imageURLs, image.URLPre)
		}
	}
	payload.Note.ImageURLs = imageURLs

	commentPreview := make([]CompactFeedComment, 0, defaultCompactCommentPreview)
	for idx, comment := range detailData.Comments.List {
		if idx >= defaultCompactCommentPreview {
			break
		}
		commentPreview = append(commentPreview, compactComment(comment, defaultCompactReplyPreview))
	}

	payload.CommentsPreview = commentPreview
	payload.CommentsShown = len(commentPreview)
	payload.CommentsTotal = len(detailData.Comments.List)
	payload.HasMoreComments = detailData.Comments.HasMore
	return payload
}

// handleCheckLoginStatus 处理检查登录状态
func (s *AppServer) handleCheckLoginStatus(ctx context.Context) *MCPToolResult {
	logrus.Info("MCP: 检查登录状态")

	status, err := s.xiaohongshuService.CheckLoginStatus(ctx)
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "检查登录状态失败: " + err.Error(),
			}},
			IsError: true,
		}
	}

	nextTool := ""
	if !status.IsLoggedIn {
		nextTool = "get_login_qrcode"
	}

	return jsonToolResult(map[string]any{
		"is_logged_in": status.IsLoggedIn,
		"username":     status.Username,
		"verified":     status.Verified,
		"source":       status.Source,
		"message":      status.Message,
		"next_tool":    nextTool,
	})
}

// handleGetLoginQrcode 处理获取登录二维码请求。
// 返回二维码图片的 Base64 编码和超时时间，供前端展示扫码登录。
func (s *AppServer) handleGetLoginQrcode(ctx context.Context) *MCPToolResult {
	logrus.Info("MCP: 获取登录扫码图片")

	result, err := s.xiaohongshuService.GetLoginQrcode(ctx)
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{Type: "text", Text: "获取登录扫码图片失败: " + err.Error()}},
			IsError: true,
		}
	}

	if result.IsLoggedIn {
		return jsonToolResult(map[string]any{
			"is_logged_in": true,
			"timeout":      result.Timeout,
			"message":      "当前已处于登录状态",
		})
	}

	now := time.Now()
	deadline := func() string {
		d, err := time.ParseDuration(result.Timeout)
		if err != nil {
			return now.Format("2006-01-02 15:04:05")
		}
		return now.Add(d).Format("2006-01-02 15:04:05")
	}()

	jsonData, err := json.MarshalIndent(map[string]any{
		"is_logged_in":    false,
		"timeout":         result.Timeout,
		"deadline":        deadline,
		"image_mime_type": "image/png",
		"message":         "请用小红书 App 扫码登录",
	}, "", "  ")
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{Type: "text", Text: "登录二维码结果序列化失败: " + err.Error()}},
			IsError: true,
		}
	}

	contents := []MCPContent{
		{Type: "text", Text: string(jsonData)},
		{
			Type:     "image",
			MimeType: "image/png",
			Data:     strings.TrimPrefix(result.Img, "data:image/png;base64,"),
		},
	}
	return &MCPToolResult{Content: contents}
}

// handleDeleteCookies 处理删除 cookies 请求，用于登录重置
func (s *AppServer) handleDeleteCookies(ctx context.Context) *MCPToolResult {
	logrus.Info("MCP: 删除 cookies，重置登录状态")

	err := s.xiaohongshuService.DeleteCookies(ctx)
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{Type: "text", Text: "删除 cookies 失败: " + err.Error()}},
			IsError: true,
		}
	}

	cookiePath := cookies.GetCookiesFilePath()
	return jsonToolResult(map[string]any{
		"success":     true,
		"cookie_path": cookiePath,
		"message":     "Cookies 已成功删除，登录状态已重置。下次操作时需要重新登录。",
	})
}

// handleGetRuntimeLogs 查询进程内运行日志
func (s *AppServer) handleGetRuntimeLogs(ctx context.Context, args RuntimeLogsArgs) *MCPToolResult {
	_ = ctx

	query := RuntimeLogQuery{
		Tail:         args.Tail,
		Contains:     args.Contains,
		SinceSeconds: args.SinceSeconds,
	}

	logrus.Infof("MCP: 查询运行日志 - tail=%d contains=%q since_seconds=%d", query.Tail, query.Contains, query.SinceSeconds)
	return jsonToolResult(s.runtimeLogsPayload(query))
}

// handleGetPublishTaskStatus 查询发布任务状态
func (s *AppServer) handleGetPublishTaskStatus(ctx context.Context, args PublishTaskStatusArgs) *MCPToolResult {
	_ = ctx

	if s.publishTasks == nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "发布任务管理器未初始化",
			}},
			IsError: true,
		}
	}

	taskID := strings.TrimSpace(args.TaskID)
	if taskID == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "缺少 task_id",
			}},
			IsError: true,
		}
	}

	result, ok := s.publishTasks.GetTaskStatus(taskID, args.EventTail)
	if !ok {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: fmt.Sprintf("未找到发布任务: %s", taskID),
			}},
			IsError: true,
		}
	}

	return jsonToolResult(result)
}

// handleListPublishTasks 列出最近发布任务
func (s *AppServer) handleListPublishTasks(ctx context.Context, args PublishTaskListArgs) *MCPToolResult {
	_ = ctx

	if s.publishTasks == nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "发布任务管理器未初始化",
			}},
			IsError: true,
		}
	}

	return jsonToolResult(s.publishTasks.ListTasks(args.Status, args.Limit))
}

// handleGetRuntimeLogs 查询进程内运行日志
func (s *AppServer) handleGetRuntimeLogs(ctx context.Context, args RuntimeLogsArgs) *MCPToolResult {
	_ = ctx

	query := RuntimeLogQuery{
		Tail:         args.Tail,
		Contains:     args.Contains,
		SinceSeconds: args.SinceSeconds,
	}

	logrus.Infof("MCP: 查询运行日志 - tail=%d contains=%q since_seconds=%d", query.Tail, query.Contains, query.SinceSeconds)
	return jsonToolResult(s.runtimeLogsPayload(query))
}

// handlePublishContent 处理发布内容
func (s *AppServer) handlePublishContent(ctx context.Context, args map[string]interface{}) *MCPToolResult {
	_ = ctx

	logrus.Info("MCP: 发布内容")

	// 解析参数
	title, _ := args["title"].(string)
	content, _ := args["content"].(string)
	imagePathsInterface, _ := args["images"].([]interface{})
	tagsInterface, _ := args["tags"].([]interface{})
	productsInterface, _ := args["products"].([]interface{})

	var imagePaths []string
	for _, path := range imagePathsInterface {
		if pathStr, ok := path.(string); ok {
			imagePaths = append(imagePaths, pathStr)
		}
	}

	var tags []string
	for _, tag := range tagsInterface {
		if tagStr, ok := tag.(string); ok {
			tags = append(tags, tagStr)
		}
	}

	var products []string
	for _, p := range productsInterface {
		if pStr, ok := p.(string); ok {
			products = append(products, pStr)
		}
	}

	// 解析定时发布参数
	scheduleAt, _ := args["schedule_at"].(string)
	visibility := parseVisibility(args)

	// 解析原创参数
	isOriginal, _ := args["is_original"].(bool)

	logrus.Infof("MCP: 发布内容 - 标题: %s, 图片数量: %d, 标签数量: %d, 定时: %s, 原创: %v, visibility: %s, 商品: %v", title, len(imagePaths), len(tags), scheduleAt, isOriginal, visibility, products)

	// 构建发布请求
	req := &PublishRequest{
		Title:      title,
		Content:    content,
		Images:     imagePaths,
		Tags:       tags,
		ScheduleAt: scheduleAt,
		IsOriginal: isOriginal,
		Visibility: visibility,
		Products:   products,
	}

	if s.publishTasks == nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "发布任务管理器未初始化",
			}},
			IsError: true,
		}
	}

	// 提交后台发布任务
	result, err := s.publishTasks.SubmitContentTask(req)
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "发布失败: " + err.Error(),
			}},
			IsError: true,
		}
	}

	return jsonToolResult(result)
}

// handlePublishVideo 处理发布视频内容（仅本地单个视频文件）
func (s *AppServer) handlePublishVideo(ctx context.Context, args map[string]interface{}) *MCPToolResult {
	_ = ctx

	logrus.Info("MCP: 发布视频内容（本地）")

	title, _ := args["title"].(string)
	content, _ := args["content"].(string)
	videoPath, _ := args["video"].(string)
	tagsInterface, _ := args["tags"].([]interface{})
	productsInterface, _ := args["products"].([]interface{})

	var tags []string
	for _, tag := range tagsInterface {
		if tagStr, ok := tag.(string); ok {
			tags = append(tags, tagStr)
		}
	}

	var products []string
	for _, p := range productsInterface {
		if pStr, ok := p.(string); ok {
			products = append(products, pStr)
		}
	}

	if videoPath == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "发布失败: 缺少本地视频文件路径",
			}},
			IsError: true,
		}
	}

	// 解析定时发布参数
	scheduleAt, _ := args["schedule_at"].(string)
	visibility := parseVisibility(args)

	logrus.Infof("MCP: 发布视频 - 标题: %s, 标签数量: %d, 定时: %s, visibility: %s, 商品: %v", title, len(tags), scheduleAt, visibility, products)

	// 构建发布请求
	req := &PublishVideoRequest{
		Title:      title,
		Content:    content,
		Video:      videoPath,
		Tags:       tags,
		ScheduleAt: scheduleAt,
		Visibility: visibility,
		Products:   products,
	}

	if s.publishTasks == nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "发布任务管理器未初始化",
			}},
			IsError: true,
		}
	}

	// 提交后台发布任务
	result, err := s.publishTasks.SubmitVideoTask(req)
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "发布失败: " + err.Error(),
			}},
			IsError: true,
		}
	}

	return jsonToolResult(result)
}

// handleListFeeds 处理获取Feeds列表
func (s *AppServer) handleListFeeds(ctx context.Context) *MCPToolResult {
	logrus.Info("MCP: 获取Feeds列表")

	result, err := s.xiaohongshuService.ListFeeds(ctx)
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "获取Feeds列表失败: " + err.Error(),
			}},
			IsError: true,
		}
	}

	return jsonToolResult(result)
}

// handleSearchFeeds 处理搜索Feeds
func (s *AppServer) handleSearchFeeds(ctx context.Context, args SearchFeedsArgs) *MCPToolResult {
	logrus.Info("MCP: 搜索Feeds")

	if args.Keyword == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "搜索Feeds失败: 缺少关键词参数",
			}},
			IsError: true,
		}
	}

	logrus.Infof("MCP: 搜索Feeds - 关键词: %s", args.Keyword)
	outputMode := parseOutputMode(args.OutputMode)

	// 将 MCP 的 FilterOption 转换为 xiaohongshu.FilterOption
	filter := xiaohongshu.FilterOption{
		SortBy:      args.Filters.SortBy,
		NoteType:    args.Filters.NoteType,
		PublishTime: args.Filters.PublishTime,
		SearchScope: args.Filters.SearchScope,
		Location:    args.Filters.Location,
	}

	result, err := s.xiaohongshuService.SearchFeeds(ctx, args.Keyword, filter)
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "搜索Feeds失败: " + err.Error(),
			}},
			IsError: true,
		}
	}

	if outputMode == outputModeFull {
		return jsonToolResult(result)
	}

	return jsonToolResult(buildCompactSearchFeedsResult(args.Keyword, result, args.Limit))
}

// handleGetFeedDetail 处理获取Feed详情
func (s *AppServer) handleGetFeedDetail(ctx context.Context, args map[string]any) *MCPToolResult {
	logrus.Info("MCP: 获取Feed详情")

	// 解析参数
	feedID, ok := args["feed_id"].(string)
	if !ok || feedID == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "获取Feed详情失败: 缺少feed_id参数",
			}},
			IsError: true,
		}
	}

	xsecToken, ok := args["xsec_token"].(string)
	if !ok || xsecToken == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "获取Feed详情失败: 缺少xsec_token参数",
			}},
			IsError: true,
		}
	}

	outputMode := outputModeCompact
	if raw, ok := args["output_mode"].(string); ok {
		outputMode = parseOutputMode(raw)
	}

	loadAll := false
	if raw, ok := args["load_all_comments"]; ok {
		switch v := raw.(type) {
		case bool:
			loadAll = v
		case string:
			if parsed, err := strconv.ParseBool(v); err == nil {
				loadAll = parsed
			}
		case float64:
			loadAll = v != 0
		}
	}

	// 解析评论配置参数，如果未提供则使用默认值
	config := xiaohongshu.DefaultCommentLoadConfig()

	if raw, ok := args["click_more_replies"]; ok {
		switch v := raw.(type) {
		case bool:
			config.ClickMoreReplies = v
		case string:
			if parsed, err := strconv.ParseBool(v); err == nil {
				config.ClickMoreReplies = parsed
			}
		}
	}

	if raw, ok := args["max_replies_threshold"]; ok {
		switch v := raw.(type) {
		case float64:
			config.MaxRepliesThreshold = int(v)
		case string:
			if parsed, err := strconv.Atoi(v); err == nil {
				config.MaxRepliesThreshold = parsed
			}
		case int:
			config.MaxRepliesThreshold = v
		}
	}

	if raw, ok := args["max_comment_items"]; ok {
		switch v := raw.(type) {
		case float64:
			config.MaxCommentItems = int(v)
		case string:
			if parsed, err := strconv.Atoi(v); err == nil {
				config.MaxCommentItems = parsed
			}
		case int:
			config.MaxCommentItems = v
		}
	}

	if raw, ok := args["scroll_speed"].(string); ok && raw != "" {
		config.ScrollSpeed = raw
	}

	logrus.Infof("MCP: 获取Feed详情 - Feed ID: %s, loadAllComments=%v, config=%+v", feedID, loadAll, config)

	result, err := s.xiaohongshuService.GetFeedDetailWithConfig(ctx, feedID, xsecToken, loadAll, config)
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "获取Feed详情失败: " + err.Error(),
			}},
			IsError: true,
		}
	}

	if outputMode == outputModeFull {
		return jsonToolResult(result)
	}

	return jsonToolResult(buildCompactFeedDetailResult(feedID, xsecToken, loadAll, result))
}

// handleUserProfile 获取用户主页
func (s *AppServer) handleUserProfile(ctx context.Context, args map[string]any) *MCPToolResult {
	logrus.Info("MCP: 获取用户主页")

	// 解析参数
	userID, ok := args["user_id"].(string)
	if !ok || userID == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "获取用户主页失败: 缺少user_id参数",
			}},
			IsError: true,
		}
	}

	xsecToken, ok := args["xsec_token"].(string)
	if !ok || xsecToken == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "获取用户主页失败: 缺少xsec_token参数",
			}},
			IsError: true,
		}
	}

	logrus.Infof("MCP: 获取用户主页 - User ID: %s", userID)

	result, err := s.xiaohongshuService.UserProfile(ctx, userID, xsecToken)
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "获取用户主页失败: " + err.Error(),
			}},
			IsError: true,
		}
	}

	return jsonToolResult(result)
}

// handleLikeFeed 处理点赞/取消点赞
func (s *AppServer) handleLikeFeed(ctx context.Context, args map[string]interface{}) *MCPToolResult {
	feedID, ok := args["feed_id"].(string)
	if !ok || feedID == "" {
		return &MCPToolResult{Content: []MCPContent{{Type: "text", Text: "操作失败: 缺少feed_id参数"}}, IsError: true}
	}
	xsecToken, ok := args["xsec_token"].(string)
	if !ok || xsecToken == "" {
		return &MCPToolResult{Content: []MCPContent{{Type: "text", Text: "操作失败: 缺少xsec_token参数"}}, IsError: true}
	}
	unlike, _ := args["unlike"].(bool)

	var res *ActionResult
	var err error

	if unlike {
		res, err = s.xiaohongshuService.UnlikeFeed(ctx, feedID, xsecToken)
	} else {
		res, err = s.xiaohongshuService.LikeFeed(ctx, feedID, xsecToken)
	}

	if err != nil {
		action := "点赞"
		if unlike {
			action = "取消点赞"
		}
		return &MCPToolResult{Content: []MCPContent{{Type: "text", Text: action + "失败: " + err.Error()}}, IsError: true}
	}

	action := "点赞"
	if unlike {
		action = "取消点赞"
	}
	return jsonToolResult(map[string]any{
		"action":  action,
		"feed_id": res.FeedID,
		"success": res.Success,
		"message": res.Message,
	})
}

// handleFavoriteFeed 处理收藏/取消收藏
func (s *AppServer) handleFavoriteFeed(ctx context.Context, args map[string]interface{}) *MCPToolResult {
	feedID, ok := args["feed_id"].(string)
	if !ok || feedID == "" {
		return &MCPToolResult{Content: []MCPContent{{Type: "text", Text: "操作失败: 缺少feed_id参数"}}, IsError: true}
	}
	xsecToken, ok := args["xsec_token"].(string)
	if !ok || xsecToken == "" {
		return &MCPToolResult{Content: []MCPContent{{Type: "text", Text: "操作失败: 缺少xsec_token参数"}}, IsError: true}
	}
	unfavorite, _ := args["unfavorite"].(bool)

	var res *ActionResult
	var err error

	if unfavorite {
		res, err = s.xiaohongshuService.UnfavoriteFeed(ctx, feedID, xsecToken)
	} else {
		res, err = s.xiaohongshuService.FavoriteFeed(ctx, feedID, xsecToken)
	}

	if err != nil {
		action := "收藏"
		if unfavorite {
			action = "取消收藏"
		}
		return &MCPToolResult{Content: []MCPContent{{Type: "text", Text: action + "失败: " + err.Error()}}, IsError: true}
	}

	action := "收藏"
	if unfavorite {
		action = "取消收藏"
	}
	return jsonToolResult(map[string]any{
		"action":  action,
		"feed_id": res.FeedID,
		"success": res.Success,
		"message": res.Message,
	})
}

// handlePostComment 处理发表评论到Feed
func (s *AppServer) handlePostComment(ctx context.Context, args map[string]interface{}) *MCPToolResult {
	logrus.Info("MCP: 发表评论到Feed")

	// 解析参数
	feedID, ok := args["feed_id"].(string)
	if !ok || feedID == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "发表评论失败: 缺少feed_id参数",
			}},
			IsError: true,
		}
	}

	xsecToken, ok := args["xsec_token"].(string)
	if !ok || xsecToken == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "发表评论失败: 缺少xsec_token参数",
			}},
			IsError: true,
		}
	}

	content, ok := args["content"].(string)
	if !ok || content == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "发表评论失败: 缺少content参数",
			}},
			IsError: true,
		}
	}

	logrus.Infof("MCP: 发表评论 - Feed ID: %s, 内容长度: %d", feedID, len(content))

	// 发表评论
	result, err := s.xiaohongshuService.PostCommentToFeed(ctx, feedID, xsecToken, content)
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "发表评论失败: " + err.Error(),
			}},
			IsError: true,
		}
	}

	return jsonToolResult(result)
}

// handleReplyComment 处理回复评论
func (s *AppServer) handleReplyComment(ctx context.Context, args map[string]interface{}) *MCPToolResult {
	logrus.Info("MCP: 回复评论")

	// 解析参数
	feedID, ok := args["feed_id"].(string)
	if !ok || feedID == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "回复评论失败: 缺少feed_id参数",
			}},
			IsError: true,
		}
	}

	xsecToken, ok := args["xsec_token"].(string)
	if !ok || xsecToken == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "回复评论失败: 缺少xsec_token参数",
			}},
			IsError: true,
		}
	}

	commentID, _ := args["comment_id"].(string)
	userID, _ := args["user_id"].(string)
	if commentID == "" && userID == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "回复评论失败: 缺少comment_id或user_id参数",
			}},
			IsError: true,
		}
	}

	content, ok := args["content"].(string)
	if !ok || content == "" {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "回复评论失败: 缺少content参数",
			}},
			IsError: true,
		}
	}

	logrus.Infof("MCP: 回复评论 - Feed ID: %s, Comment ID: %s, User ID: %s, 内容长度: %d", feedID, commentID, userID, len(content))

	// 回复评论
	result, err := s.xiaohongshuService.ReplyCommentToFeed(ctx, feedID, xsecToken, commentID, userID, content)
	if err != nil {
		return &MCPToolResult{
			Content: []MCPContent{{
				Type: "text",
				Text: "回复评论失败: " + err.Error(),
			}},
			IsError: true,
		}
	}

	return jsonToolResult(result)
}
