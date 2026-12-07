package app

import (
	"context"

	"myblogx/internal/article/domain"
)

// Update 更新文章。
//
// 规范顺序（统一走 submitPipeline）：
//  1. 只读校验归属与站点写作开关（在内容过滤之前：非作者不触发过滤与违规记录，同时防探测）；
//  2. 提交类更新先过账号闸门 EnsureCanPublish（在内容过滤之前：禁言 / 封禁作者不触发过滤与违规计分）；
//  3. 过滤本次实际修改的文本字段；
//  4. 基于过滤后文本在内存计算更新意图（与写事务共用 resolveUpdateIntent）；
//  5. 事务外完成配额预占、同步风险扫描与同步质量闸门；
//  6. 写事务重读文章，走统一纯落点表 resolveSubmitLanding 落库与发事件。
func (s *Service) Update(ctx context.Context, cmd UpdateArticleCmd) (*UpdateResult, error) {
	policy := s.publishPolicyForUpdate(cmd)

	// 1. 只读加载并校验归属与写作开关：必须在内容过滤之前，防止非作者触发
	//    content_filter_hit / 违规计分，同时保持防探测语义（统一返回 ErrArticleNotFound）。
	var baseArticle *domain.Article
	if err := s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		a, err := r.Articles().Find(ctx, cmd.ArticleID)
		if err != nil {
			return err
		}
		if !domain.CanBeEditedBy(a, cmd.Actor) {
			return domain.ErrArticleNotFound
		}
		if err := domain.CheckWriteOnUpdate(a, cmd.Actor, cmd.TargetStatus, policy.WritePolicy); err != nil {
			return err
		}
		baseArticle = a
		return nil
	}); err != nil {
		return nil, err
	}

	// 2. 提交类更新在过滤之前先过账号闸门：禁言 / 封禁作者提交自己的文章不得触发
	//    content_filter_hit 落库或违规计分（在归属校验之后，保留防探测顺序）。
	preFilterArticle := *baseArticle
	preFlags, err := preFilterArticle.ApplyEdit(editPatchFromCmd(cmd), s.clock.Now())
	if err != nil {
		return nil, err
	}
	preIntent := resolveUpdateIntent(&preFilterArticle, preFlags, cmd.TargetStatus, policy.SkipExamining)
	if preIntent.IsSubmit && s.publishGate != nil {
		if err := s.publishGate.EnsureCanPublish(ctx, cmd.Actor.UserID); err != nil {
			return nil, err
		}
	}

	// 3. 内容过滤：只过滤本次实际要改的非 nil 字段。
	filteredCount := 0
	hits := hitFacts{}
	if cmd.Title != nil {
		masked, count, hit := s.filterArticleText(ctx, cmd.Actor.UserID, cmd.ArticleID, *cmd.Title)
		cmd.Title, filteredCount, hits.Block, hits.Watch = &masked, filteredCount+count, hits.Block || hit.Block, hits.Watch || hit.Watch
	}
	if cmd.Abstract != nil {
		masked, count, hit := s.filterArticleText(ctx, cmd.Actor.UserID, cmd.ArticleID, *cmd.Abstract)
		cmd.Abstract, filteredCount, hits.Block, hits.Watch = &masked, filteredCount+count, hits.Block || hit.Block, hits.Watch || hit.Watch
	}
	if cmd.Content != nil {
		masked, count, hit := s.filterArticleText(ctx, cmd.Actor.UserID, cmd.ArticleID, *cmd.Content)
		cmd.Content, filteredCount, hits.Block, hits.Watch = &masked, filteredCount+count, hits.Block || hit.Block, hits.Watch || hit.Watch
	}

	// 4. 在内存副本上用过滤后的文本解析提交意图（与写事务共用 resolveUpdateIntent）。
	previewFlags, err := baseArticle.ApplyEdit(editPatchFromCmd(cmd), s.clock.Now())
	if err != nil {
		return nil, err
	}
	previewIntent := resolveUpdateIntent(baseArticle, previewFlags, cmd.TargetStatus, policy.SkipExamining)

	// 5. 事务外同步检查：账号闸门（若过滤前未判提交但过滤后触发提交的兜底）、配额预占、同步风险扫描、同步质量闸门。
	check, err := s.pipeline().prepareSubmit(ctx, prepareSubmitInput{
		Actor:             cmd.Actor,
		ArticleID:         cmd.ArticleID,
		ExistingArticleID: cmd.ArticleID,
		Title:             baseArticle.Title(),
		Content:           baseArticle.Content(),
		Policy:            policy,
		Hits:              hits,
		IsSubmit:          previewIntent.IsSubmit,
		CheckPublishGate:  !preIntent.IsSubmit,
	})
	if err != nil {
		return nil, err
	}

	// 5. 写事务：重读文章、再次校验、套用统一落点表。
	var (
		result  *UpdateResult
		landing submitLanding
		noop    bool
	)
	err = s.tx.WithinTx(ctx, func(ctx context.Context, r Repos) error {
		a, err := r.Articles().FindForUpdate(ctx, cmd.ArticleID)
		if err != nil {
			return err
		}
		if !domain.CanBeEditedBy(a, cmd.Actor) {
			return domain.ErrArticleNotFound
		}
		if err := domain.CheckWriteOnUpdate(a, cmd.Actor, cmd.TargetStatus, policy.WritePolicy); err != nil {
			return err
		}

		if cmd.CategorySet && cmd.CategoryID != nil {
			if err := ensureCategoryOwned(ctx, r, a.AuthorID(), *cmd.CategoryID); err != nil {
				return err
			}
		}

		var tagIDs []domain.TagID
		if cmd.TagIDs != nil {
			tags, err := loadUsableTags(ctx, r, *cmd.TagIDs, policy.TagLimit)
			if err != nil {
				return err
			}
			for _, t := range tags {
				tagIDs = append(tagIDs, t.ID())
			}
		}

		now := s.clock.Now()
		flags, err := a.ApplyEdit(editPatchFromCmd(cmd), now)
		if err != nil {
			return err
		}

		tagsReplaced := cmd.TagIDs != nil
		if tagsReplaced {
			a.SetTags(tagIDs, now)
		}

		// 没有任何字段变化时直接返回，不写库（Noop 分支）。
		if flags == (domain.EditFlags{}) && !tagsReplaced && cmd.TargetStatus == nil {
			noop = true
			result = &UpdateResult{Article: a, Changed: false, FilteredCount: filteredCount}
			return nil
		}

		intent := resolveUpdateIntent(a, flags, cmd.TargetStatus, policy.SkipExamining)

		landing = resolveSubmitLanding(submitLandingInput{
			IsCreate:       false,
			IsSubmit:       intent.IsSubmit,
			ExplicitDraft:  intent.ExplicitDraft,
			Policy:         policy,
			HitDisposition: check.HitDisposition,
			RiskRejected:   check.RiskRejected,
			GateRejected:   check.GateRejected,
		})

		// 系统直接拒是终局（同步风险 / 关键词 reject / 合规自动拒都留有复盘任务）：
		// 除直接重投外，同样禁止借显式退草稿或 HitDraft 编辑撤销复盘任务后绕道重投（INV-PUB-004）。
		if check.HitDisposition != HitReject && (intent.IsSubmit || landing.ToDraft || landing.CancelTasksReason != "") {
			if err := rejectSystemRejectedResubmit(ctx, r, a.ID()); err != nil {
				return err
			}
		}

		if landing.ApplyTransition {
			if landing.ToDraft {
				if err := a.BackToDraft(now); err != nil {
					return err
				}
			} else if landing.SubmitOutcome {
				if err := a.SubmitWithOutcome(landing.Status, landing.Visibility, now); err != nil {
					return err
				}
			}
		}
		if landing.CancelTasksReason != "" {
			if err := cancelPendingReviewTasks(ctx, r, a.ID(), landing.CancelTasksReason, now); err != nil {
				return err
			}
		}
		if landing.SaveRiskTask {
			if err := saveRiskRejectionTask(ctx, s, r, a, now); err != nil {
				return err
			}
		}

		if err := r.Articles().Update(ctx, a); err != nil {
			return err
		}
		if tagsReplaced {
			if err := r.Tags().ReplaceArticleTags(ctx, a.ID(), tagIDs); err != nil {
				return err
			}
		}

		result = &UpdateResult{
			Article:       a,
			Changed:       true,
			Resubmitted:   landing.Resubmitted,
			TagsReplaced:  tagsReplaced,
			FilteredCount: filteredCount,
		}
		return emit(ctx, r, landing.EventName, a.ID())
	})

	if err != nil {
		s.releaseSubmitQuota(ctx, check.Reservation)
		return nil, err
	}
	if landing.ReturnGateRejection {
		return nil, newQualityRejection(cmd.ArticleID, check.Verdict, policy.QualityGate.PassScore)
	}
	if landing.ReturnRiskRejection {
		return nil, newRiskRejection()
	}
	if noop || !landing.KeepQuota {
		s.releaseSubmitQuota(ctx, check.Reservation)
	}
	return result, nil
}

// editPatchFromCmd 把更新入参投影成领域层能应用的补丁。
func editPatchFromCmd(cmd UpdateArticleCmd) domain.EditPatch {
	return domain.EditPatch{
		Title:          cmd.Title,
		Abstract:       cmd.Abstract,
		Content:        cmd.Content,
		CategoryID:     cmd.CategoryID,
		CategorySet:    cmd.CategorySet,
		Cover:          cmd.Cover,
		CommentsToggle: cmd.CommentsToggle,
		Visibility:     cmd.Visibility,
	}
}
