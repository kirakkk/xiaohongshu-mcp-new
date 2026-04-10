package xiaohongshu

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/sirupsen/logrus"
)

// CommentFeedAction 表示 Feed 评论动作
type CommentFeedAction struct {
	page *rod.Page
}

// NewCommentFeedAction 创建 Feed 评论动作
func NewCommentFeedAction(page *rod.Page) *CommentFeedAction {
	return &CommentFeedAction{page: page}
}

// PostComment 发表评论到 Feed
func (f *CommentFeedAction) PostComment(ctx context.Context, feedID, xsecToken, content string) error {
	// 不使用 Context(ctx)，避免继承外部 context 的超时
	page := f.page.Timeout(60 * time.Second)

	if _, err := navigateFeedDetailWithFallback(page, feedID, xsecToken); err != nil {
		return err
	}

	elem, err := page.Element("div.input-box div.content-edit span")
	if err != nil {
		logrus.Warnf("Failed to find comment input box: %v", err)
		return fmt.Errorf("未找到评论输入框，该帖子可能不支持评论或网页端不可访问: %w", err)
	}

	if err := elem.Click(proto.InputMouseButtonLeft, 1); err != nil {
		logrus.Warnf("Failed to click comment input box: %v", err)
		return fmt.Errorf("无法点击评论输入框: %w", err)
	}

	elem2, err := page.Element("div.input-box div.content-edit p.content-input")
	if err != nil {
		logrus.Warnf("Failed to find comment input field: %v", err)
		return fmt.Errorf("未找到评论输入区域: %w", err)
	}

	if err := elem2.Input(content); err != nil {
		logrus.Warnf("Failed to input comment content: %v", err)
		return fmt.Errorf("无法输入评论内容: %w", err)
	}

	time.Sleep(1 * time.Second)

	submitButton, err := page.Element("div.bottom button.submit")
	if err != nil {
		logrus.Warnf("Failed to find submit button: %v", err)
		return fmt.Errorf("未找到提交按钮: %w", err)
	}

	if err := submitButton.Click(proto.InputMouseButtonLeft, 1); err != nil {
		logrus.Warnf("Failed to click submit button: %v", err)
		return fmt.Errorf("无法点击提交按钮: %w", err)
	}

	time.Sleep(1 * time.Second)

	logrus.Infof("Comment posted successfully to feed: %s", feedID)
	return nil
}

// ReplyToComment 回复指定评论
func (f *CommentFeedAction) ReplyToComment(ctx context.Context, feedID, xsecToken, commentID, userID, content string) error {
	// 增加超时时间，因为需要滚动查找评论
	// 注意：不使用 Context(ctx)，避免继承外部 context 的超时
	page := f.page.Timeout(5 * time.Minute)
	if _, err := navigateFeedDetailWithFallback(page, feedID, xsecToken); err != nil {
		return err
	}

	// 等待评论容器加载
	time.Sleep(2 * time.Second)

	// 使用 Go 实现的查找逻辑
	commentEl, err := findCommentElement(page, commentID, userID)
	if err != nil {
		return fmt.Errorf("无法找到评论: %w", err)
	}

	// 滚动到评论位置
	logrus.Info("滚动到评论位置...")
	commentEl.MustScrollIntoView()
	time.Sleep(1 * time.Second)

	logrus.Info("准备点击回复按钮")
	if err := clickReplyButton(commentEl); err != nil {
		return fmt.Errorf("点击回复按钮失败: %w", err)
	}

	time.Sleep(1 * time.Second)

	// 查找回复输入框
	inputEl, err := page.Element("div.input-box div.content-edit p.content-input")
	if err != nil {
		return fmt.Errorf("无法找到回复输入框: %w", err)
	}

	// 输入内容
	if err := inputEl.Input(content); err != nil {
		return fmt.Errorf("输入回复内容失败: %w", err)
	}

	time.Sleep(500 * time.Millisecond)

	// 查找并点击提交按钮
	submitBtn, err := page.Element("div.bottom button.submit")
	if err != nil {
		return fmt.Errorf("无法找到提交按钮: %w", err)
	}

	if err := submitBtn.Click(proto.InputMouseButtonLeft, 1); err != nil {
		return fmt.Errorf("点击提交按钮失败: %w", err)
	}

	time.Sleep(2 * time.Second)
	logrus.Infof("回复评论成功")
	return nil
}

// findCommentElement 查找指定评论元素（参考 feed_detail.go 的滚动逻辑）
func findCommentElement(page *rod.Page, commentID, userID string) (*rod.Element, error) {
	logrus.Infof("开始查找评论 - commentID: %s, userID: %s", commentID, userID)

	const maxAttempts = 100
	const scrollInterval = 800 * time.Millisecond

	// 先滚动到评论区
	scrollToCommentsArea(page)
	time.Sleep(1 * time.Second)

	var lastCommentCount = 0
	stagnantChecks := 0

	logrus.Infof("开始循环查找，最大尝试次数: %d", maxAttempts)

	for attempt := 0; attempt < maxAttempts; attempt++ {
		logrus.Infof("=== 查找尝试 %d/%d ===", attempt+1, maxAttempts)

		// === 1. 先用页面状态中的评论内容/作者做 DOM 兜底定位 ===
		if el, found := findCommentElementByState(page, commentID, userID); found {
			logrus.Infof("✓ 通过页面状态和 DOM 文本找到评论 (尝试 %d 次)", attempt+1)
			return el, nil
		}

		// === 2. 检查是否到达底部 ===
		if checkEndContainer(page) {
			logrus.Info("已到达评论底部，未找到目标评论")
			break
		}

		// === 3. 获取当前评论数量 ===
		currentCount := getCommentCount(page)
		logrus.Infof("当前评论数: %d", currentCount)

		if currentCount != lastCommentCount {
			logrus.Infof("✓ 评论数增加: %d -> %d", lastCommentCount, currentCount)
			lastCommentCount = currentCount
			stagnantChecks = 0
		} else {
			stagnantChecks++
			if stagnantChecks%5 == 0 {
				logrus.Infof("评论数停滞 %d 次", stagnantChecks)
			}
		}

		// === 4. 停滞检测 ===
		if stagnantChecks >= 10 {
			logrus.Info("评论数量停滞超过10次，可能已加载完所有评论")
			break
		}

		// === 5. 先滚动到最后一个评论（触发懒加载）===
		if currentCount > 0 {
			logrus.Infof("滚动到最后一个评论（共 %d 条）", currentCount)

			// 使用 Go 获取所有评论元素
			elements, err := page.Timeout(2 * time.Second).Elements(".parent-comment, .comment-item, .comment")
			if err == nil && len(elements) > 0 {
				// 滚动到最后一个评论
				lastComment := elements[len(elements)-1]
				err := lastComment.ScrollIntoView()
				if err != nil {
					logrus.Warnf("滚动到最后一个评论失败: %v", err)
				}
			} else {
				logrus.Warnf("未找到评论元素: %v", err)
			}
			time.Sleep(300 * time.Millisecond)
		}

		// === 6. 继续向下滚动 ===
		logrus.Infof("继续向下滚动...")
		_, err := page.Eval(`() => { window.scrollBy(0, window.innerHeight * 0.8); return true; }`)
		if err != nil {
			logrus.Warnf("滚动失败: %v", err)
		}
		time.Sleep(500 * time.Millisecond)

		// === 7. 滚动后立即查找（边滚动边查找）===
		// 优先通过 commentID 查找（使用 Timeout 避免长时间等待）
		if commentID != "" {
			selector := fmt.Sprintf("#comment-%s", commentID)
			logrus.Infof("尝试通过 commentID 查找: %s", selector)

			// 使用 Timeout 避免长时间等待
			el, err := page.Timeout(2 * time.Second).Element(selector)
			if err == nil && el != nil {
				logrus.Infof("✓ 通过 commentID 找到评论: %s (尝试 %d 次)", commentID, attempt+1)
				return el, nil
			}
			logrus.Infof("未找到 commentID (2秒超时)")
		}

		// 通过 userID 查找
		if userID != "" {
			logrus.Infof("尝试通过 userID 查找: %s", userID)

			// 使用 Timeout 避免长时间等待
			elements, err := page.Timeout(2 * time.Second).Elements(".comment-item, .comment, .parent-comment")
			if err == nil && len(elements) > 0 {
				logrus.Infof("找到 %d 个评论元素", len(elements))
				for i, el := range elements {
					// 快速检查，不等待
					userEl, err := el.Timeout(500 * time.Millisecond).Element(fmt.Sprintf(`[data-user-id="%s"]`, userID))
					if err == nil && userEl != nil {
						logrus.Infof("✓ 通过 userID 在第 %d 个元素中找到评论: %s (尝试 %d 次)", i+1, userID, attempt+1)
						return el, nil
					}
				}
				logrus.Infof("在 %d 个元素中未找到匹配的 userID", len(elements))
			} else {
				logrus.Infof("获取评论元素失败或超时: %v", err)
			}
		}

		logrus.Infof("本次尝试未找到目标评论，继续下一轮...")

		// === 8. 等待内容加载 ===
		time.Sleep(scrollInterval)
	}

	return nil, fmt.Errorf("未找到评论 (commentID: %s, userID: %s), 尝试次数: %d", commentID, userID, maxAttempts)
}

type commentDOMProbe struct {
	TargetFound bool   `json:"target_found"`
	DOMFound    bool   `json:"dom_found"`
	BodyHasText bool   `json:"body_has_text"`
	HTMLHasID   bool   `json:"html_has_id"`
	Content     string `json:"content"`
	Nickname    string `json:"nickname"`
	ClassName   string `json:"class_name"`
	TextPreview string `json:"text_preview"`
}

func findCommentElementByState(page *rod.Page, commentID, userID string) (*rod.Element, bool) {
	result, err := page.Timeout(3*time.Second).Eval(`(commentID, userID) => {
		const out = {
			target_found: false,
			dom_found: false,
			body_has_text: false,
			html_has_id: false,
			content: "",
			nickname: "",
			class_name: "",
			text_preview: ""
		};

		const map = window.__INITIAL_STATE__ &&
			window.__INITIAL_STATE__.note &&
			window.__INITIAL_STATE__.note.noteDetailMap;
		const roots = map ? Object.values(map) : [];
		const stack = [];
		for (const root of roots) {
			const list = root && root.comments && Array.isArray(root.comments.list) ? root.comments.list : [];
			stack.push(...list);
		}

		let target = null;
		while (stack.length > 0) {
			const item = stack.shift();
			if (!item) continue;
			const uid = item.userInfo && item.userInfo.userId;
			if ((commentID && item.id === commentID) || (userID && uid === userID)) {
				target = item;
				break;
			}
			if (Array.isArray(item.subComments)) stack.push(...item.subComments);
		}
		if (!target) return JSON.stringify(out);

		out.target_found = true;
		out.content = target.content || "";
		out.nickname = (target.userInfo && (target.userInfo.nickname || target.userInfo.nickName)) || "";
		out.body_has_text = !!(out.content && document.body && document.body.innerText.includes(out.content));
		out.html_has_id = !!(commentID && document.documentElement && document.documentElement.innerHTML.includes(commentID));

		const isVisible = (el) => {
			const style = window.getComputedStyle(el);
			const rect = el.getBoundingClientRect();
			return style && style.display !== "none" && style.visibility !== "hidden" && rect.width > 0 && rect.height > 0;
		};
		const nodes = Array.from(document.querySelectorAll(".parent-comment, .comment-item, [class*='comment'], div, li, section, article"));
		const matches = nodes.filter((el) => {
			if (!isVisible(el)) return false;
			const text = el.innerText || "";
			if (!out.content || !text.includes(out.content)) return false;
			return !out.nickname || text.includes(out.nickname);
		});
		matches.sort((a, b) => (a.innerText || "").length - (b.innerText || "").length);

		const matched = matches[0];
		if (!matched) return JSON.stringify(out);
		const container = matched.closest(".parent-comment, .comment-item, [class*='comment']") || matched;
		document.querySelectorAll("[data-codex-comment-target='1']").forEach((el) => el.removeAttribute("data-codex-comment-target"));
		container.setAttribute("data-codex-comment-target", "1");
		out.dom_found = true;
		out.class_name = String(container.className || "");
		out.text_preview = (container.innerText || "").slice(0, 160);
		return JSON.stringify(out);
	}`, commentID, userID)
	if err != nil {
		logrus.Debugf("通过页面状态查找评论 DOM 失败: %v", err)
		return nil, false
	}

	var probe commentDOMProbe
	if err := json.Unmarshal([]byte(result.Value.String()), &probe); err != nil {
		logrus.Debugf("解析评论 DOM 探测结果失败: %v", err)
		return nil, false
	}
	if !probe.DOMFound {
		if probe.TargetFound {
			logrus.Infof("页面状态存在目标评论，但 DOM 未渲染: body_has_text=%v html_has_id=%v content=%q nickname=%q",
				probe.BodyHasText, probe.HTMLHasID, probe.Content, probe.Nickname)
		}
		return nil, false
	}

	el, err := page.Timeout(2 * time.Second).Element(`[data-codex-comment-target="1"]`)
	if err != nil {
		logrus.Warnf("已标记目标评论但无法重新获取 DOM 元素: %v", err)
		return nil, false
	}
	logrus.Infof("评论 DOM 命中: class=%q text=%q", probe.ClassName, probe.TextPreview)
	return el, true
}

func clickReplyButton(commentEl *rod.Element) error {
	if replyBtn, err := commentEl.Element(".right .interactions .reply"); err == nil {
		return replyBtn.Click(proto.InputMouseButtonLeft, 1)
	}

	result, err := commentEl.Eval(`() => {
		const root = this;
		const candidates = Array.from(root.querySelectorAll("button, span, div, a"));
		const reply = candidates.find((el) => {
			const text = (el.innerText || el.textContent || "").trim();
			const cls = String(el.className || "");
			return text === "回复" || text.endsWith("回复") || cls.includes("reply");
		});
		if (!reply) return false;
		reply.click();
		return true;
	}`)
	if err != nil {
		return err
	}
	if !result.Value.Bool() {
		return fmt.Errorf("无法找到回复按钮")
	}
	return nil
}
