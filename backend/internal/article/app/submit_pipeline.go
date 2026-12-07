package app

import (
	"context"
	"time"

	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/review"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum/article_review_enum"
)

// submitPipeline 是文章同步提交流水线的私有协作者（ADR-0001 规则 5）。
//
// Create 与 Update 共用同一条规范顺序与同一张纯落点表，消除两处各自维护
// 状态迁移、事件选择、复盘任务与配额归还导致的语义漂移（E1–E5）。
type submitPipeline struct {
	svc *Service
}

func (s *Service) pipeline() submitPipeline {
	return submitPipeline{svc: s}
}

// updateIntent 是 Update 路径的意图解析结果，只读预演与写事务共用同一份判定。
type updateIntent struct {
	ExplicitDraft    bool
	ExplicitSubmit   bool
	AutoResubmit     bool
	IdempotentSubmit bool
	IsSubmit         bool
}

// resolveUpdateIntent 统一计算本次更新的提交意图（只读预演与写事务共用）。
func resolveUpdateIntent(
	a *domain.Article, flags domain.EditFlags, target *domain.Status, skipExamining bool,
) updateIntent {
	explicitDraft := target != nil && *target == domain.StatusDraft
	explicitSubmit := target != nil && *target == domain.StatusExamining
	autoResubmit := a.NeedsReReview(flags, skipExamining)
	idempotentSubmit := explicitSubmit && a.Status() == domain.StatusPublished && skipExamining
	isSubmit := !explicitDraft && !idempotentSubmit && (explicitSubmit || autoResubmit)
	return updateIntent{
		ExplicitDraft:    explicitDraft,
		ExplicitSubmit:   explicitSubmit,
		AutoResubmit:     autoResubmit,
		IdempotentSubmit: idempotentSubmit,
		IsSubmit:         isSubmit,
	}
}

// preTxCheckResult 是写事务外同步检查的汇总结论。
type preTxCheckResult struct {
	Reservation    SubmitQuotaReservation
	HitDisposition string
	RiskRejected   bool
	GateRejected   bool
	Verdict        qualityVerdict
}

// prepareSubmitInput 是写事务外同步检查的全部入参。
type prepareSubmitInput struct {
	Actor             domain.Viewer
	ArticleID         domain.ArticleID
	ExistingArticleID domain.ArticleID
	Title             string
	Content           string
	Policy            PublishPolicy
	Hits              hitFacts
	IsSubmit          bool
	CheckPublishGate  bool
	PreReserved       SubmitQuotaReservation
}

// prepareSubmit 在数据库事务之外完成：账号闸门（可选）、配额预占、同步风险扫描与同步质量闸门。
//
// ExistingArticleID 非零表示已有文章（Update），才会跑同步风险扫描读历史评分；
// 新建文章没有历史评分记录，不再做无意义的空 ID 扫描。
func (p submitPipeline) prepareSubmit(ctx context.Context, in prepareSubmitInput) (preTxCheckResult, error) {
	out := preTxCheckResult{
		Reservation:    in.PreReserved,
		HitDisposition: p.svc.dispositionAfterFilter(in.Hits),
	}
	if !in.IsSubmit {
		return out, nil
	}

	if in.CheckPublishGate && p.svc.publishGate != nil {
		if err := p.svc.publishGate.EnsureCanPublish(ctx, in.Actor.UserID); err != nil {
			p.svc.releaseSubmitQuota(ctx, out.Reservation)
			return preTxCheckResult{}, err
		}
	}

	if out.Reservation == nil {
		res, err := p.svc.reserveSubmitQuota(ctx, in.Actor)
		if err != nil {
			return preTxCheckResult{}, err
		}
		out.Reservation = res
	}

	// 命中处置非 release 时短路后续所有机器判据（ADR-0037 §1）：
	// 配额已预占且不归还，但不再跑风险扫描与质量评分。
	if out.HitDisposition != HitRelease {
		return out, nil
	}

	if !in.Policy.SkipExamining && !in.ExistingArticleID.IsZero() {
		risk, err := p.svc.scanSubmitRisk(ctx, in.ExistingArticleID, in.Content)
		if err != nil {
			p.svc.releaseSubmitQuota(ctx, out.Reservation)
			return preTxCheckResult{}, err
		}
		out.RiskRejected = risk.Rejected
	}

	if in.Policy.NeedsSyncQualityGate() && !out.RiskRejected {
		gateVerdict, err := p.svc.judgeQuality(ctx, in.Policy.QualityGate, QualityGateInput{
			ArticleID:     in.ArticleID,
			AuthorID:      in.Actor.UserID,
			Title:         in.Title,
			Content:       in.Content,
			UpdatedAt:     p.svc.clock.Now(),
			AuthorIsAdmin: in.Actor.IsAdmin(),
		})
		if err != nil {
			p.svc.releaseSubmitQuota(ctx, out.Reservation)
			return preTxCheckResult{}, err
		}
		out.Verdict = gateVerdict
		out.GateRejected = !gateVerdict.Passed
	}

	return out, nil
}

// submitLandingInput 是纯落点表的输入。
type submitLandingInput struct {
	IsCreate            bool
	IsSubmit            bool
	ExplicitDraft       bool
	Policy              PublishPolicy
	RequestedVisibility domain.Visibility
	HitDisposition      string
	RiskRejected        bool
	GateRejected        bool
}

// submitLanding 是纯落点表的输出：统一决定状态、可见性、审核任务、事件名、配额与返回错误。
type submitLanding struct {
	Status              domain.Status
	Visibility          domain.Visibility
	SetSubmittedAt      bool
	ApplyTransition     bool
	ToDraft             bool
	SubmitOutcome       bool
	Resubmitted         bool
	SaveRiskTask        bool
	CancelTasksReason   string
	EventName           string
	KeepQuota           bool
	ReturnRiskRejection bool
	ReturnGateRejection bool
}

// resolveSubmitLanding 是 Create 与 Update 共用的唯一纯落点表。
func resolveSubmitLanding(in submitLandingInput) submitLanding {
	switch in.HitDisposition {
	case HitReject:
		// 关键词 reject 是终局：不论新建/更新、草稿/提交，一律落已拒绝 + 留复盘任务 + 发 rejected 事件。
		return submitLanding{
			Status:              domain.StatusRejected,
			Visibility:          domain.VisibilityVisible,
			SetSubmittedAt:      true,
			ApplyTransition:     true,
			SubmitOutcome:       true,
			Resubmitted:         true,
			SaveRiskTask:        true,
			CancelTasksReason:   "内容包含不允许发布的词",
			EventName:           EventArticleRejected,
			KeepQuota:           in.IsSubmit,
			ReturnRiskRejection: true,
		}
	case HitDraft:
		// 关键词 draft 退回草稿：只有真正的「提交」才计配额并发 EventArticleFilterDrafted；
		// 普通存草稿不发带"本次提交照常计入当日配额"文案的通知事件。
		eventName := EventArticleUpdated
		if in.IsSubmit {
			eventName = EventArticleFilterDrafted
		} else if in.IsCreate {
			eventName = EventArticleCreated
		} else if in.ExplicitDraft {
			eventName = EventArticleBackToDraft
		}
		return submitLanding{
			Status:            domain.StatusDraft,
			Visibility:        domain.NormalizeVisibility(in.RequestedVisibility),
			ApplyTransition:   true,
			ToDraft:           true,
			CancelTasksReason: "内容包含不允许发布的词，已退回草稿",
			EventName:         eventName,
			KeepQuota:         in.IsSubmit,
		}
	}

	if !in.IsSubmit {
		if in.IsCreate {
			return submitLanding{
				Status:     domain.StatusDraft,
				Visibility: domain.NormalizeVisibility(in.RequestedVisibility),
				EventName:  EventArticleCreated,
			}
		}
		if in.ExplicitDraft {
			return submitLanding{
				Status:            domain.StatusDraft,
				ApplyTransition:   true,
				ToDraft:           true,
				CancelTasksReason: "作者改回草稿",
				EventName:         EventArticleBackToDraft,
			}
		}
		return submitLanding{
			EventName: EventArticleUpdated,
		}
	}

	outcome := decideSubmit(in.Policy, in.GateRejected, in.RiskRejected)
	if outcome.Rejected {
		return submitLanding{
			Status:              domain.StatusRejected,
			Visibility:          domain.VisibilityVisible,
			SetSubmittedAt:      true,
			ApplyTransition:     true,
			SubmitOutcome:       true,
			Resubmitted:         true,
			SaveRiskTask:        true,
			CancelTasksReason:   "内容检查未通过",
			EventName:           EventArticleRejected,
			KeepQuota:           true,
			ReturnRiskRejection: true,
		}
	}
	if in.GateRejected {
		eventName := EventArticleUpdated
		if in.IsCreate {
			eventName = EventArticleCreated
		}
		return submitLanding{
			Status:              domain.StatusDraft,
			Visibility:          domain.VisibilityVisible,
			ApplyTransition:     true,
			ToDraft:             true,
			CancelTasksReason:   "文章质量未达标",
			EventName:           eventName,
			KeepQuota:           true,
			ReturnGateRejection: true,
		}
	}

	return submitLanding{
		Status:            outcome.Status,
		Visibility:        outcome.Visibility,
		SetSubmittedAt:    true,
		ApplyTransition:   true,
		SubmitOutcome:     true,
		Resubmitted:       true,
		CancelTasksReason: "作者重新提交",
		EventName:         EventArticlePublished,
		KeepQuota:         true,
	}
}

// saveRiskRejectionTask 给一次同步风险直接拒（或关键词 reject）留一条待处理复盘任务。
func saveRiskRejectionTask(ctx context.Context, s *Service, r Repos, a *domain.Article, now time.Time) error {
	return r.Reviews().Save(ctx, review.NewTask(review.NewTaskParams{
		ID:            ctype.NewID(s.ids.NextReviewTaskID()),
		ArticleID:     a.ID(),
		AuthorID:      a.AuthorID(),
		ArticleTitle:  a.Title(),
		PublishStatus: a.Status(),
		Source:        review.Source(article_review_enum.SourceRiskCheck),
		Now:           now,
	}))
}
