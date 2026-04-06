package main

import "github.com/xpzouying/xiaohongshu-mcp/xiaohongshu"

// HTTP API 响应类型

// ErrorResponse 错误响应
type ErrorResponse struct {
	Error   string `json:"error"`
	Code    string `json:"code"`
	Details any    `json:"details,omitempty"`
}

// SuccessResponse 成功响应
type SuccessResponse struct {
	Success bool   `json:"success"`
	Data    any    `json:"data"`
	Message string `json:"message,omitempty"`
}

// MCP 相关类型（用于内部转换）

// MCPToolResult MCP 工具结果（内部使用）
type MCPToolResult struct {
	Content []MCPContent `json:"content"`
	IsError bool         `json:"isError,omitempty"`
}

// MCPContent MCP 内容（内部使用）
type MCPContent struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

// CompactMCPAuthor 供 compact 输出使用的作者信息
type CompactMCPAuthor struct {
	UserID   string `json:"user_id,omitempty"`
	Nickname string `json:"nickname,omitempty"`
}

// CompactMCPEngagement 供 compact 输出使用的互动数据
type CompactMCPEngagement struct {
	Likes       string `json:"likes,omitempty"`
	Comments    string `json:"comments,omitempty"`
	Collections string `json:"collections,omitempty"`
	Shares      string `json:"shares,omitempty"`
}

// CompactSearchFeedItem 供 search_feeds compact 输出使用的条目
type CompactSearchFeedItem struct {
	Rank                int                  `json:"rank"`
	FeedID              string               `json:"feed_id"`
	XsecToken           string               `json:"xsec_token"`
	Title               string               `json:"title,omitempty"`
	ModelType           string               `json:"model_type,omitempty"`
	NoteType            string               `json:"note_type,omitempty"`
	Author              CompactMCPAuthor     `json:"author,omitempty"`
	Engagement          CompactMCPEngagement `json:"engagement,omitempty"`
	CoverURL            string               `json:"cover_url,omitempty"`
	VideoDurationSecond int                  `json:"video_duration_seconds,omitempty"`
}

// CompactSearchFeedsResult 供 search_feeds compact 输出使用
type CompactSearchFeedsResult struct {
	OutputMode string                  `json:"output_mode"`
	Keyword    string                  `json:"keyword"`
	Returned   int                     `json:"returned"`
	Total      int                     `json:"total"`
	Items      []CompactSearchFeedItem `json:"items"`
	RawHint    string                  `json:"raw_hint,omitempty"`
}

// CompactFeedNote 供 get_feed_detail compact 输出使用
type CompactFeedNote struct {
	FeedID              string               `json:"feed_id"`
	XsecToken           string               `json:"xsec_token"`
	URL                 string               `json:"url"`
	Title               string               `json:"title,omitempty"`
	DescPreview         string               `json:"desc_preview,omitempty"`
	Type                string               `json:"type,omitempty"`
	PublishedAt         string               `json:"published_at,omitempty"`
	IPLocation          string               `json:"ip_location,omitempty"`
	Author              CompactMCPAuthor     `json:"author,omitempty"`
	Engagement          CompactMCPEngagement `json:"engagement,omitempty"`
	ImageCount          int                  `json:"image_count"`
	ImageURLs           []string             `json:"image_urls,omitempty"`
	VideoDurationSecond int                  `json:"video_duration_seconds,omitempty"`
}

// CompactFeedComment 供 get_feed_detail compact 输出使用的评论
type CompactFeedComment struct {
	CommentID      string               `json:"comment_id"`
	User           CompactMCPAuthor     `json:"user,omitempty"`
	Content        string               `json:"content"`
	LikeCount      string               `json:"like_count,omitempty"`
	CreatedAt      string               `json:"created_at,omitempty"`
	IPLocation     string               `json:"ip_location,omitempty"`
	ReplyCount     string               `json:"reply_count,omitempty"`
	Tags           []string             `json:"tags,omitempty"`
	RepliesPreview []CompactFeedComment `json:"replies_preview,omitempty"`
}

// CompactFeedDetailResult 供 get_feed_detail compact 输出使用
type CompactFeedDetailResult struct {
	OutputMode      string               `json:"output_mode"`
	Accessible      bool                 `json:"accessible"`
	FeedID          string               `json:"feed_id"`
	LoadAllComments bool                 `json:"load_all_comments"`
	Note            CompactFeedNote      `json:"note"`
	CommentsPreview []CompactFeedComment `json:"comments_preview,omitempty"`
	CommentsShown   int                  `json:"comments_shown"`
	CommentsTotal   int                  `json:"comments_total"`
	HasMoreComments bool                 `json:"has_more_comments"`
	RawHint         string               `json:"raw_hint,omitempty"`
}

// CommentLoadConfig 评论加载配置
type CommentLoadConfig struct {
	// 是否点击"更多回复"按钮
	ClickMoreReplies bool `json:"click_more_replies,omitempty"`
	// 回复数量阈值，超过这个数量的"更多"按钮将被跳过（0表示不跳过任何）
	MaxRepliesThreshold int `json:"max_replies_threshold,omitempty"`
	// 最大加载评论数（.parent-comment数量），0表示加载所有
	MaxCommentItems int `json:"max_comment_items,omitempty"`
	// 滚动速度等级: slow(慢速), normal(正常), fast(快速)
	ScrollSpeed string `json:"scroll_speed,omitempty"`
}

// FeedDetailRequest Feed详情请求
type FeedDetailRequest struct {
	FeedID          string             `json:"feed_id" binding:"required"`
	XsecToken       string             `json:"xsec_token" binding:"required"`
	LoadAllComments bool               `json:"load_all_comments,omitempty"`
	CommentConfig   *CommentLoadConfig `json:"comment_config,omitempty"`
}

type SearchFeedsRequest struct {
	Keyword string                   `json:"keyword" binding:"required"`
	Filters xiaohongshu.FilterOption `json:"filters,omitempty"`
}

// FeedDetailResponse Feed详情响应
type FeedDetailResponse struct {
	FeedID string `json:"feed_id"`
	Data   any    `json:"data"`
}

// PostCommentRequest 发表评论请求
type PostCommentRequest struct {
	FeedID    string `json:"feed_id" binding:"required"`
	XsecToken string `json:"xsec_token" binding:"required"`
	Content   string `json:"content" binding:"required"`
}

// PostCommentResponse 发表评论响应
type PostCommentResponse struct {
	FeedID  string `json:"feed_id"`
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// ReplyCommentRequest 回复评论请求
type ReplyCommentRequest struct {
	FeedID    string `json:"feed_id" binding:"required"`
	XsecToken string `json:"xsec_token" binding:"required"`
	CommentID string `json:"comment_id" binding:"required_without=UserID"`
	UserID    string `json:"user_id" binding:"required_without=CommentID"`
	Content   string `json:"content" binding:"required"`
}

// ReplyCommentResponse 回复评论响应
type ReplyCommentResponse struct {
	FeedID          string `json:"feed_id"`
	TargetCommentID string `json:"target_comment_id,omitempty"`
	TargetUserID    string `json:"target_user_id,omitempty"`
	Success         bool   `json:"success"`
	Message         string `json:"message"`
}

// UserProfileRequest 用户主页请求
type UserProfileRequest struct {
	UserID    string `json:"user_id" binding:"required"`
	XsecToken string `json:"xsec_token" binding:"required"`
}

// ActionResult 通用动作响应（点赞/收藏等）
type ActionResult struct {
	FeedID  string `json:"feed_id"`
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// RuntimeLogQuery 运行日志查询参数
type RuntimeLogQuery struct {
	Tail         int    `json:"tail,omitempty"`
	Contains     string `json:"contains,omitempty"`
	SinceSeconds int    `json:"since_seconds,omitempty"`
}

// RuntimeLogEntry 运行日志条目
type RuntimeLogEntry struct {
	CapturedAt string `json:"captured_at"`
	Source     string `json:"source"`
	Message    string `json:"message"`
}

// RuntimeLogsResult 运行日志查询结果
type RuntimeLogsResult struct {
	Scope        string            `json:"scope"`
	Tail         int               `json:"tail"`
	Contains     string            `json:"contains,omitempty"`
	SinceSeconds int               `json:"since_seconds,omitempty"`
	Since        string            `json:"since,omitempty"`
	Matched      int               `json:"matched"`
	Returned     int               `json:"returned"`
	Truncated    bool              `json:"truncated"`
	Entries      []RuntimeLogEntry `json:"entries"`
}
