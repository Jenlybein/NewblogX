package app

import (
	"context"
	"time"

	"myblogx/internal/apperr"
	"myblogx/internal/media/domain"
)

// CensorNow 主动对一张图跑一次内容审核，并把结论落库。
//
// 这是"审核结论"的第二条来源（第一条是七牛回调）。它存在的理由很直接：
// 回调需要公网可达的回调地址，域名被封或地址配错时永远等不到；
// 而这条是出站请求，本机就能拿到结论。
//
// 调用失败时**不改状态**：图继续停在待审核，由超时扫描转人工队列。
// 绝不因为"审核没跑起来"就放行。
func (s *Service) CensorNow(ctx context.Context, image *domain.Image) error {
	if !s.cfg().AuditEnabled || image == nil || s.storage == nil {
		return nil
	}
	suggestion, err := s.storage.Censor(ctx, image.Bucket, image.ObjectKey)
	if err != nil {
		if s.logger != nil {
			s.logger.Warnf("主动审核失败（图保持待审核）: image=%s key=%s err=%v",
				image.ID, image.ObjectKey, err)
		}
		return err
	}
	status := domain.StatusFromSuggestion(suggestion)
	_, err = s.applyTransition(ctx, image, status, domain.AuditSourceActive)
	return err
}

// ApproveAudit 管理员人工放行一张待审核/疑似图片。
//
// 只允许从 Reviewing / Pending 放行：
//   - Blocked 是终局（对象已删），"放行"没有意义，也不能让它看起来可用；
//   - Pass 本来就可展示，重复放行没有意义。
//
// 放行与解禁统一走 applyTransition，避免状态和存储侧脱节。
func (s *Service) ApproveAudit(ctx context.Context, id domain.ImageID) (*domain.Image, error) {
	image, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if image.Status == domain.StatusBlocked {
		return nil, apperr.NewWithMessage(apperr.CodeImageAuditInvalid,
			"该图已被判定违规（对象已删除），不能放行")
	}
	if !image.Status.CanTransition(domain.StatusPass, domain.AuditSourceManual) {
		return nil, apperr.NewWithMessage(apperr.CodeImageAuditInvalid, "当前状态无需放行")
	}
	changed, err := s.applyTransition(ctx, &image, domain.StatusPass, domain.AuditSourceManual)
	if err != nil {
		return nil, err
	}
	if !changed {
		if image.Status == domain.StatusBlocked {
			return nil, apperr.NewWithMessage(apperr.CodeImageAuditInvalid,
				"该图已被判定违规（对象已删除），不能放行")
		}
		return nil, apperr.NewWithMessage(apperr.CodeImageAuditInvalid, "当前状态无需放行")
	}
	return &image, nil
}

// RejectAudit 管理员驳回一张图（判定违规）。
//
// 与回调判定违规走同一条 applyTransition 副作用链：状态置 blocked（终局）+ 计分 + 按开关删对象。
func (s *Service) RejectAudit(ctx context.Context, id domain.ImageID) (*domain.Image, error) {
	image, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if image.Status == domain.StatusBlocked {
		return nil, apperr.NewWithMessage(apperr.CodeImageAuditInvalid, "该图已被判定违规")
	}
	changed, err := s.applyTransition(ctx, &image, domain.StatusBlocked, domain.AuditSourceManual)
	if err != nil {
		return nil, err
	}
	if !changed && image.Status == domain.StatusBlocked {
		return nil, apperr.NewWithMessage(apperr.CodeImageAuditInvalid, "该图已被判定违规")
	}
	return &image, nil
}

// SweepAuditTimeout 把"等太久还没结论"的待审核图转进人工队列。
//
// 只扫 StatusPending（ADR-0034 决策 2）：已在 StatusReviewing 的图已经进人工队列
// 并在转入时禁用过存储对象，不能每分钟重复扫它并重复调 SetEnabled(false)
// （还会占满单批 100 条额度，饿死后面的 pending 行）。
func (s *Service) SweepAuditTimeout(ctx context.Context, beforeUnix int64) (int, error) {
	if !s.cfg().AuditEnabled {
		return 0, nil
	}
	pending := domain.StatusPending
	cutoff := time.Unix(beforeUnix, 0)
	images, _, err := s.repo.List(ctx, domain.Query{Page: 1, Limit: 100, Status: &pending, EndAt: &cutoff})
	if err != nil {
		return 0, err
	}
	moved := 0
	for i := range images {
		image := images[i]
		if image.CreatedAt.Unix() >= beforeUnix {
			continue
		}
		changed, err := s.applyTransition(ctx, &image, domain.StatusReviewing, domain.AuditSourceTimeout)
		if err != nil {
			if s.logger != nil {
				s.logger.Warnf("超时转人工失败: image=%s err=%v", image.ID, err)
			}
			continue
		}
		if changed {
			moved++
		}
	}
	return moved, nil
}
