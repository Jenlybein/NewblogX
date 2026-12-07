package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	articleapp "myblogx/internal/article/app"
	"myblogx/internal/article/domain/review"
	chatdomain "myblogx/internal/chat/domain"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	notificationapp "myblogx/internal/notification/app"
	"myblogx/internal/platform/cdc/outboxrelay"
	"myblogx/internal/platform/es/articlesync"

	"gorm.io/gorm"
)

// OutboxWiringOptions 是本进程中继策略的**显式输入**，由 main 按进程角色决定。
type OutboxWiringOptions struct {
	// DeliverChatPush 表示本进程持有私信 WS 连接池，可以投递私信通知。
	DeliverChatPush bool
}

// WireOutboxRelay 启动 outbox 中继，并注册领域事件的真实下游。
func WireOutboxRelay(infra *Infra, opts OutboxWiringOptions) {
	if infra == nil || infra.DB == nil {
		return
	}

	relay := outboxrelay.New(infra.DB, infra.Logger, relayOptions(infra, opts))

	registerOutboxSubscribers(relay, infra)

	// 注册为进程内实例，river 的 CDC 路径通过它入队。
	outboxrelay.SetCurrent(relay)
	relay.Run()
}

// registerOutboxSubscribers 把领域事件的真实下游挂到中继上。
func registerOutboxSubscribers(relay *outboxrelay.Relay, infra *Infra) {
	if relay == nil {
		return
	}

	// 发布判定：评分 → 质量闸门 → 合规判定，全部收口在 article/app.Service.JudgePendingPublish。
	relay.On(articleapp.EventArticleCreated, publishJudgeSubscriber(infra))
	relay.On(articleapp.EventArticlePublished, publishJudgeSubscriber(infra))

	// 通知：审核结果 / 命中词退草稿 / 管理员强制退草稿。
	relay.On(articleapp.EventArticlePublished, notifySubscriber(infra))
	relay.On(articleapp.EventArticleRejected, notifySubscriber(infra))
	relay.On(articleapp.EventArticleFilterDrafted, notifySubscriber(infra))
	relay.On(articleapp.EventArticleForceDemoted, forceDemoteNoticeSubscriber(infra))

	// 通知：互动类（点赞 / 收藏）。
	relay.On(articleapp.EventArticleDigg, diggNotifySubscriber(infra))
	relay.On(articleapp.EventArticleFavorited, favorNotifySubscriber(infra))

	// 私信：HTTP 落库是唯一真相，WS 只做通知。
	relay.On(chatdomain.EventMessageSent, chatSubscriber(infra))
	relay.On(chatdomain.EventMessagesRead, chatSubscriber(infra))

	// 搜索索引：文章删除后必须真的把文档移除。
	relay.On(articleapp.EventArticleDeleted, articleDeletedIndexSubscriber(infra))
}

// articleDeletedIndexSubscriber 在文章删除后移除对应的搜索索引文档。
func articleDeletedIndexSubscriber(infra *Infra) outboxrelay.Subscriber {
	return func(_ context.Context, e outboxrelay.Event) error {
		if infra == nil {
			return nil
		}
		articleID := e.AggregateID
		if articleID.IsZero() {
			return nil
		}
		if infra.ESClient == nil {
			return nil
		}
		return articlesync.DeleteESDocs(infra.DB, infra.ESClient, []ctype.ID{articleID})
	}
}

// relayOptions 把配置里的保留期参数映射成中继参数。
func relayOptions(infra *Infra, wire OutboxWiringOptions) outboxrelay.Options {
	opts := outboxrelay.Options{}
	if !wire.DeliverChatPush {
		opts.SkipEventNames = []string{chatdomain.EventMessageSent, chatdomain.EventMessagesRead}
	}
	if infra == nil || infra.Config == nil {
		return opts
	}
	o := infra.Config.Outbox
	opts.RetentionDone = time.Duration(o.RetentionHours) * time.Hour
	opts.RetentionDead = time.Duration(o.DeadRetentionHours) * time.Hour
	opts.CleanupInterval = time.Duration(o.CleanupIntervalMinutes) * time.Minute
	opts.CleanupLimit = o.CleanupBatchSize
	return opts
}

// sendDedupSystemNotice 是发件箱与发布判定共用的唯一幂等系统通知实现。
//
// 中继是 at-least-once，消息表不能加去重列（零 DDL），统一按
// (receiver_id, link_herf, content) 查重后再调 notificationService.NotifySystem。
func sendDedupSystemNotice(
	ctx context.Context,
	infra *Infra,
	receiverID, actionUserID ctype.ID,
	linkTitle, linkHref, content string,
) error {
	if infra == nil || infra.DB == nil || notificationService == nil {
		return nil
	}
	var exists int64
	if err := infra.DB.WithContext(ctx).Table(noticeMessageRow{}.TableName()).
		Where("receiver_id = ? AND link_herf = ? AND content = ?", receiverID, linkHref, content).
		Count(&exists).Error; err != nil {
		return err
	}
	if exists > 0 {
		return nil
	}
	return notificationService.NotifySystem(ctx, notificationapp.SystemNotice{
		Receiver:   receiverID.Uint64(),
		ActionUser: actionUserID.Uint64(),
		Content:    content,
		LinkTitle:  linkTitle,
		LinkHref:   linkHref,
	})
}

// userIsAdmin 回查作者是否管理员（异步链路没有登录态）。
func userIsAdmin(ctx context.Context, infra *Infra, userID ctype.ID) (bool, error) {
	if infra == nil || infra.DB == nil || userID.IsZero() {
		return false, nil
	}
	var row noticeUserRoleRow
	err := infra.DB.WithContext(ctx).Table(row.TableName()).
		Select("role").Where("id = ?", userID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return row.Role == enum.RoleAdmin, nil
}

// notifySubscriber 在审核通过/拒绝/命中词退草稿时给作者发系统通知。
func notifySubscriber(infra *Infra) outboxrelay.Subscriber {
	return func(ctx context.Context, e outboxrelay.Event) error {
		articleID := e.AggregateID
		if articleID.IsZero() {
			return nil
		}

		var article noticeArticleRow
		if err := infra.DB.WithContext(ctx).Where("id = ?", articleID).Take(&article).Error; err != nil {
			// 查不到（多半已删除）：没有可通知的对象，直接结束，不重试。
			return nil
		}

		var content string
		switch e.EventName {
		case articleapp.EventArticlePublished:
			if article.PublishStatus != int(enum.ArticleStatusPublished) ||
				article.Visibility != string(enum.ArticleVisibilityVisible) {
				return nil
			}
			content = fmt.Sprintf("您的文章《%s》已发布!", article.Title)
		case articleapp.EventArticleFilterDrafted:
			content = fmt.Sprintf(
				"您的文章《%s》已退回草稿：内容包含不允许发布的词，本次提交照常计入当日配额。请修改后重新提交。",
				article.Title)
		case articleapp.EventArticleRejected:
			reason, err := newArticleService(infra).RejectionReason(ctx, articleID)
			if err != nil {
				return err
			}
			content = rejectionContent(article.Title, reason)
		default:
			return nil
		}

		linkHref := fmt.Sprintf("/article/%s", articleID)
		return sendDedupSystemNotice(ctx, infra, article.AuthorID, article.AuthorID, article.Title, linkHref, content)
	}
}

// rejectionContent 是驳回通知的正文。
func rejectionContent(title, reason string) string {
	text := review.ReasonText(reason)
	if text == review.ReasonLabel(review.ReasonRiskCheck) || text == articleapp.ComplianceRejectionLabel() {
		return fmt.Sprintf("您的文章《%s》未通过内容检查，已被拒绝。\n原因：%s", title, text)
	}
	return fmt.Sprintf("您的文章《%s》审核失败，请修改后再提交!\n失败原因：%s", title, text)
}

// interactionPayload 是点赞/收藏事件体（article_id + actor_id）。
type interactionPayload struct {
	ArticleID ctype.ID `json:"article_id"`
	ActorID   ctype.ID `json:"actor_id"`
}

// loadInteraction 读出互动通知需要的信息：文章（作者、标题）与操作者。
func loadInteraction(ctx context.Context, infra *Infra, e outboxrelay.Event) (article noticeArticleRow, actorID ctype.ID, ok bool) {
	var payload interactionPayload
	if err := json.Unmarshal([]byte(e.Payload), &payload); err != nil {
		return noticeArticleRow{}, "", false
	}
	if e.AggregateID.IsZero() || payload.ActorID.IsZero() {
		return noticeArticleRow{}, "", false
	}
	if err := infra.DB.WithContext(ctx).Where("id = ?", e.AggregateID).
		Take(&article).Error; err != nil {
		return noticeArticleRow{}, "", false
	}
	return article, payload.ActorID, true
}

// diggNotifySubscriber 点赞通知：告诉作者"某某赞了你的文章"。
func diggNotifySubscriber(infra *Infra) outboxrelay.Subscriber {
	return func(ctx context.Context, e outboxrelay.Event) error {
		article, actorID, ok := loadInteraction(ctx, infra, e)
		if !ok || notificationService == nil {
			return nil
		}
		return notificationService.NotifyArticleDigg(ctx, notificationapp.InteractionNotice{
			Receiver:     article.AuthorID.Uint64(),
			ActionUser:   actorID.Uint64(),
			ArticleID:    article.ID,
			ArticleTitle: article.Title,
		})
	}
}

// favorNotifySubscriber 收藏通知：告诉作者"某某收藏了你的文章"。
func favorNotifySubscriber(infra *Infra) outboxrelay.Subscriber {
	return func(ctx context.Context, e outboxrelay.Event) error {
		article, actorID, ok := loadInteraction(ctx, infra, e)
		if !ok || notificationService == nil {
			return nil
		}
		return notificationService.NotifyArticleFavor(ctx, notificationapp.InteractionNotice{
			Receiver:     article.AuthorID.Uint64(),
			ActionUser:   actorID.Uint64(),
			ArticleID:    article.ID,
			ArticleTitle: article.Title,
		})
	}
}

// CloseOutboxRelay 停掉中继（停机时调用）。
func CloseOutboxRelay() {
	relay := outboxrelay.Current()
	if relay == nil {
		return
	}
	relay.Close()
}
