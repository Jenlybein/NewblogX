package imageref

import (
	"errors"
	"net/url"
	"strings"

	"myblogx/conf"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum/image_ref_enum"

	"gorm.io/gorm"
)

const (
	// 有界批量上限：在 3.6G 生产主机上把 mysqldump/批量事件的单次内存与 SQL 占位符锁死在低水位。
	maxRefBatchOwners = 100
	maxRefInsertRows  = 200
	maxRefLookupKeys  = 500
)

type refCandidate struct {
	Field    image_ref_enum.RefField
	Position int
	URL      string
}

type resolvedCandidate struct {
	Field     image_ref_enum.RefField
	Position  int
	ObjectKey string
}

type ownerRefPlan struct {
	OwnerID    ctype.ID
	Candidates []refCandidate
}

func DeleteOwnerRefs(tx *gorm.DB, refType image_ref_enum.RefType, ownerID ctype.ID) error {
	if tx == nil {
		return errors.New("tx is required")
	}
	return tx.Unscoped().Where("ref_type = ? AND owner_id = ?", refType, ownerID).Delete(&imageRefRow{}).Error
}

func DeleteOwnersRefs(tx *gorm.DB, refType image_ref_enum.RefType, ownerIDs []ctype.ID) error {
	if tx == nil {
		return errors.New("tx is required")
	}
	if len(ownerIDs) == 0 {
		return nil
	}
	if len(ownerIDs) == 1 {
		return DeleteOwnerRefs(tx, refType, ownerIDs[0])
	}
	return tx.Unscoped().Where("ref_type = ? AND owner_id IN ?", refType, ownerIDs).Delete(&imageRefRow{}).Error
}

func DeleteImageRefsByImageIDs(tx *gorm.DB, imageIDs []ctype.ID) error {
	if tx == nil {
		return errors.New("tx is required")
	}
	if len(imageIDs) == 0 {
		return nil
	}
	return tx.Unscoped().Where("image_id IN ?", imageIDs).Delete(&imageRefRow{}).Error
}

func replaceOwnerRefs(tx *gorm.DB, qiNiuConfig conf.QiNiu, refType image_ref_enum.RefType, ownerID ctype.ID, candidates []refCandidate) error {
	if err := DeleteOwnerRefs(tx, refType, ownerID); err != nil {
		return err
	}
	if len(candidates) == 0 {
		return nil
	}

	prefix := normalizedKeyPrefix(qiNiuConfig.Prefix)
	resolved, objectKeys := resolveCandidatesOnce(candidates, prefix)
	if len(objectKeys) == 0 {
		return nil
	}

	imageIDMap, err := lookupImageIDsByObjectKeys(tx, objectKeys)
	if err != nil {
		return err
	}

	refs := make([]imageRefRow, 0, len(resolved))
	for _, item := range resolved {
		imageID, ok := imageIDMap[item.ObjectKey]
		if !ok {
			continue
		}
		refs = append(refs, imageRefRow{
			ImageID:  imageID,
			RefType:  refType,
			OwnerID:  ownerID,
			Field:    item.Field,
			Position: item.Position,
		})
	}
	if len(refs) == 0 {
		return nil
	}
	return tx.Create(&refs).Error
}

// replaceOwnersRefsBatch 按有界批次一次完成多个 owner 的对象键反查、旧引用删除与新引用批量写入。
// 同一批次内若出现重复 ownerID，仅保留最后一条记录的引用集合，避免触发唯一键冲突。
func replaceOwnersRefsBatch(tx *gorm.DB, qiNiuConfig conf.QiNiu, refType image_ref_enum.RefType, plans []ownerRefPlan) error {
	if tx == nil {
		return errors.New("tx is required")
	}
	if len(plans) == 0 {
		return nil
	}
	if len(plans) == 1 {
		return replaceOwnerRefs(tx, qiNiuConfig, refType, plans[0].OwnerID, plans[0].Candidates)
	}

	// 同批内去重（保留最后出现的行，与逐行依次覆盖的语义完全等价）。
	ownerIndex := make(map[ctype.ID]int, len(plans))
	dedup := make([]ownerRefPlan, 0, len(plans))
	for _, plan := range plans {
		if idx, exists := ownerIndex[plan.OwnerID]; exists {
			dedup[idx] = plan
			continue
		}
		ownerIndex[plan.OwnerID] = len(dedup)
		dedup = append(dedup, plan)
	}

	prefix := normalizedKeyPrefix(qiNiuConfig.Prefix)
	ownerIDs := make([]ctype.ID, 0, len(dedup))
	seenKeys := make(map[string]struct{}, len(dedup)*2)
	objectKeys := make([]string, 0, len(dedup)*2)

	type resolvedOwner struct {
		ownerID ctype.ID
		items   []resolvedCandidate
	}
	resolvedOwners := make([]resolvedOwner, 0, len(dedup))
	totalResolved := 0

	for _, plan := range dedup {
		ownerIDs = append(ownerIDs, plan.OwnerID)
		if len(plan.Candidates) == 0 {
			continue
		}
		items := make([]resolvedCandidate, 0, len(plan.Candidates))
		for _, candidate := range plan.Candidates {
			objectKey := extractObjectKeyWithPrefix(candidate.URL, prefix)
			if objectKey == "" {
				continue
			}
			items = append(items, resolvedCandidate{
				Field:     candidate.Field,
				Position:  candidate.Position,
				ObjectKey: objectKey,
			})
			if _, ok := seenKeys[objectKey]; !ok {
				seenKeys[objectKey] = struct{}{}
				objectKeys = append(objectKeys, objectKey)
			}
		}
		if len(items) > 0 {
			resolvedOwners = append(resolvedOwners, resolvedOwner{ownerID: plan.OwnerID, items: items})
			totalResolved += len(items)
		}
	}

	var imageIDMap map[string]ctype.ID
	if len(objectKeys) > 0 {
		var err error
		imageIDMap, err = lookupImageIDsByObjectKeys(tx, objectKeys)
		if err != nil {
			return err
		}
	}

	refs := make([]imageRefRow, 0, totalResolved)
	for _, owner := range resolvedOwners {
		for _, item := range owner.items {
			imageID, ok := imageIDMap[item.ObjectKey]
			if !ok {
				continue
			}
			refs = append(refs, imageRefRow{
				ImageID:  imageID,
				RefType:  refType,
				OwnerID:  owner.ownerID,
				Field:    item.Field,
				Position: item.Position,
			})
		}
	}

	return tx.Transaction(func(batchTx *gorm.DB) error {
		if err := DeleteOwnersRefs(batchTx, refType, ownerIDs); err != nil {
			return err
		}
		if len(refs) == 0 {
			return nil
		}
		return batchTx.CreateInBatches(&refs, maxRefInsertRows).Error
	})
}

func lookupImageIDsByObjectKeys(tx *gorm.DB, objectKeys []string) (map[string]ctype.ID, error) {
	imageIDMap := make(map[string]ctype.ID, len(objectKeys))
	for start := 0; start < len(objectKeys); start += maxRefLookupKeys {
		end := start + maxRefLookupKeys
		if end > len(objectKeys) {
			end = len(objectKeys)
		}
		var images []imageKeyRow
		if err := tx.Select("id", "object_key").Where("object_key IN ?", objectKeys[start:end]).Find(&images).Error; err != nil {
			return nil, err
		}
		for _, image := range images {
			imageIDMap[image.ObjectKey] = image.ID
		}
	}
	return imageIDMap, nil
}

func resolveCandidatesOnce(candidates []refCandidate, prefix string) ([]resolvedCandidate, []string) {
	resolved := make([]resolvedCandidate, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	keys := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		objectKey := extractObjectKeyWithPrefix(candidate.URL, prefix)
		if objectKey == "" {
			continue
		}
		resolved = append(resolved, resolvedCandidate{
			Field:     candidate.Field,
			Position:  candidate.Position,
			ObjectKey: objectKey,
		})
		if _, ok := seen[objectKey]; !ok {
			seen[objectKey] = struct{}{}
			keys = append(keys, objectKey)
		}
	}
	return resolved, keys
}

func normalizedKeyPrefix(rawPrefix string) string {
	prefix := strings.Trim(rawPrefix, "/")
	if prefix == "" {
		return "images/images/"
	}
	return prefix + "/images/"
}

// ExtractObjectKey 从一段图片 URL（或裸 object key）反解出对象键。
//
// 反解失败返回空串，调用方应当**丢弃**这条引用：账本与孤儿图清单都靠
// 这个规则判定"这个 URL 是不是某个已知图片"，两边必须用同一份实现，
// 否则清单会凭空多出/少掉引用（例如换过存储域名时大面积匹配不上）。
func ExtractObjectKey(raw string, qiNiuConfig conf.QiNiu) string {
	return extractObjectKeyWithPrefix(raw, normalizedKeyPrefix(qiNiuConfig.Prefix))
}

func extractObjectKeyWithPrefix(raw, keyPrefix string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = strings.TrimPrefix(raw, "/")
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") && !strings.ContainsAny(raw, "?#") {
		if strings.HasPrefix(raw, keyPrefix) {
			return raw
		}
		return ""
	}
	if parsed, err := url.Parse(raw); err == nil {
		raw = parsed.Path
	}
	raw = strings.TrimPrefix(strings.TrimSpace(raw), "/")
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, keyPrefix) {
		return raw
	}
	return ""
}
