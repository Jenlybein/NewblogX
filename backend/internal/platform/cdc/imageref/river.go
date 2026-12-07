package imageref

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"myblogx/conf"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum/image_ref_enum"
	"myblogx/internal/platform/cdc/canalbase"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/platform/log/writer"
	"myblogx/internal/platform/safego"

	"github.com/go-mysql-org/go-mysql/canal"
	"github.com/go-mysql-org/go-mysql/mysql"
	"github.com/go-mysql-org/go-mysql/replication"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

type posSaver struct {
	pos   mysql.Position
	force bool
}

// River 基于 MySQL Binlog 的图片引用关系监听服务
// 作用：监听文章/用户/横幅/收藏表的数据变化，自动维护图片引用关系，并持久化 binlog 位点避免重启重复全量转储。
type River struct {
	canal      *canal.Canal
	cfg        conf.ImageRefRiver
	qiNiu      func() conf.QiNiu
	log        *logrus.Logger
	logOptions writer.Options
	db         *gorm.DB

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	master        *masterInfo
	syncCh        chan posSaver
	flushInterval time.Duration
}

// NewRiver 初始化图片引用关系监听服务
// qiNiuConfig 传函数：桶名/域名/前缀都可能在后台被改，
// 而引用解析靠 prefix 从 URL 反解 object key，缓存旧值会让引用关系对不上。
func NewRiver(config conf.ImageRefRiver, qiNiuConfig func() conf.QiNiu, logger *logrus.Logger, db *gorm.DB) (*River, error) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &River{
		cfg:    config,
		qiNiu:  qiNiuConfig,
		log:    logger,
		db:     db,
		ctx:    ctx,
		cancel: cancel,
		syncCh: make(chan posSaver, 4096),
	}

	master, err := loadMasterInfo(resolvePositionDir(), logger)
	if err != nil {
		cancel()
		return nil, err
	}
	r.master = master

	// 初始化 canal 客户端
	if err := r.newCanal(); err != nil {
		cancel()
		return nil, err
	}
	// 设置 binlog 事件处理器
	r.canal.SetEventHandler(&eventHandler{river: r})
	return r, nil
}

// SetDataDir 覆盖位点文件目录（空串表示仅内存不落盘，便于测试隔离）。
func (r *River) SetDataDir(dir string) error {
	master, err := loadMasterInfo(dir, r.log)
	if err != nil {
		return err
	}
	r.master = master
	return nil
}

func (r *River) SetLogOptions(deps writer.Options) {
	r.logOptions = deps
}

// imageRefTables 是图片引用需要监听的四张核心业务表
var imageRefTables = []string{"article_models", "user_models", "banner_models", "favorite_models"}

// newCanal 配置并创建 MySQL Binlog 监听客户端
func (r *River) newCanal() error {
	schema := strings.TrimSpace(r.cfg.Schema)
	spec := canalbase.Spec{Tables: map[string][]string{schema: imageRefTables}}

	c, err := canalbase.Build(canalbase.MySQL{
		Addr:           r.cfg.Mysql.Addr,
		User:           r.cfg.Mysql.User,
		Password:       r.cfg.Mysql.Password,
		Charset:        r.cfg.Charset,
		Flavor:         r.cfg.Flavor,
		ServerID:       r.cfg.ServerID,
		DumpExec:       r.cfg.DumpExec,
		SkipMasterData: r.cfg.SkipMasterData,
	}, spec, r.log)
	if err != nil {
		return err
	}

	canalbase.PrepareDump(c, spec)
	r.canal = c
	return nil
}

// Run 启动图片引用监听服务：有历史位点则 RunFrom 增量续传，无位点才触发首次全量转储。
func (r *River) Run() error {
	if r.syncCh != nil {
		r.wg.Add(1)
		safego.Go(func(recovered any, stack []byte) {
			if r.log != nil {
				r.log.Errorf("ImageRef 位点循环 panic: %v\n%s", recovered, stack)
			}
		}, r.syncLoop)
	}

	pos := r.master.Position()
	if pos.Name != "" {
		return r.canal.RunFrom(pos)
	}
	return r.canal.Run()
}

// Close 优雅关闭图片引用监听并强制落盘最新位点。
func (r *River) Close() {
	if r == nil {
		return
	}
	if r.cancel != nil {
		r.cancel()
	}
	if r.canal != nil {
		r.canal.Close()
	}
	r.wg.Wait()
	if r.master != nil {
		_ = r.master.Close()
	}
}

func (r *River) syncLoop() {
	defer r.wg.Done()

	interval := r.flushInterval
	if interval <= 0 {
		interval = 3 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var (
		lastSavedTime = time.Now()
		pending       mysql.Position
		hasPending    bool
	)

	save := func(pos mysql.Position, force bool) bool {
		if r.master == nil {
			hasPending = false
			return true
		}
		var err error
		if force {
			err = r.master.SaveForce(pos)
		} else {
			err = r.master.Save(pos)
		}
		if err != nil {
			if r.log != nil {
				r.log.Errorf("保存 ImageRef 位点失败，停止同步: 位点=%s 错误=%v", pos, err)
			}
			if r.cancel != nil {
				r.cancel()
			}
			return false
		}
		lastSavedTime = time.Now()
		hasPending = false
		return true
	}

	for {
		select {
		case v := <-r.syncCh:
			pending, hasPending = v.pos, true
			if v.force || time.Since(lastSavedTime) >= interval {
				if !save(pending, true) {
					return
				}
			}
		case <-ticker.C:
			if hasPending {
				if !save(pending, true) {
					return
				}
			}
		case <-r.ctx.Done():
			for {
				select {
				case v := <-r.syncCh:
					pending, hasPending = v.pos, true
				default:
					if hasPending && r.master != nil {
						_ = r.master.SaveForce(pending)
					}
					return
				}
			}
		}
	}
}

// eventHandler 实现 canal.EventHandler 接口，处理数据库行事件
type eventHandler struct{ river *River }

type imageRefTask struct {
	CdcJobID    string
	Stream      string
	SourceTable string
	Action      string
	TargetKey   string
}

type batchRebuildItem struct {
	rowIndex int
	snapshot rowSnapshot
	plan     ownerRefPlan
	payload  replayPayload
}

// OnRow 处理数据表行变化（增/删/改）
func (h *eventHandler) OnRow(e *canal.RowsEvent) error {
	// 根据表名获取对应的引用类型、重建函数与批量提取函数
	refType, rebuildByRow, extractPlan, ok := tableHandler(e.Table.Name)
	if !ok {
		// 非监听表，直接忽略
		return nil
	}

	// 当前批次行的列布局固定，索引映射只构建一次并在本批次复用。
	columnNames := make([]string, 0, len(e.Table.Columns))
	for _, column := range e.Table.Columns {
		columnNames = append(columnNames, column.Name)
	}
	layout := newRowLayout(columnNames)

	// 根据操作类型处理
	switch e.Action {
	case canal.DeleteAction:
		ownerIDs := extractRowIDs(e)
		if len(ownerIDs) == 0 {
			return nil
		}
		return h.handleDeleteBatch(e, refType, ownerIDs)
	case canal.InsertAction:
		qiNiuCfg := h.currentQiNiu()
		return h.handleInsertBatch(e, layout, qiNiuCfg, refType, rebuildByRow, extractPlan)
	case canal.UpdateAction:
		qiNiuCfg := h.currentQiNiu()
		return h.handleUpdateBatch(e, layout, qiNiuCfg, refType, rebuildByRow, extractPlan)
	}
	return nil
}

func (h *eventHandler) currentQiNiu() conf.QiNiu {
	if h.river == nil || h.river.qiNiu == nil {
		return conf.QiNiu{}
	}
	return h.river.qiNiu()
}

func (h *eventHandler) handleDeleteBatch(e *canal.RowsEvent, refType image_ref_enum.RefType, ownerIDs []ctype.ID) error {
	for start := 0; start < len(ownerIDs); start += maxRefBatchOwners {
		end := start + maxRefBatchOwners
		if end > len(ownerIDs) {
			end = len(ownerIDs)
		}
		chunk := ownerIDs[start:end]
		if len(chunk) == 1 {
			ownerID := chunk[0]
			task := newImageRefTask(h.river, e, start, fmt.Sprintf("owner_id=%s", ownerID))
			if err := h.river.runTaskWithRetry(task, replayPayload{
				OwnerID: ownerID.String(),
				RefType: refType.String(),
			}, func() error {
				return DeleteOwnerRefs(h.river.db, refType, ownerID)
			}); err != nil {
				return err
			}
			continue
		}

		if err := DeleteOwnersRefs(h.river.db, refType, chunk); err == nil {
			h.emitBatchSuccess(e, start, len(chunk))
			continue
		}

		// 批量失败时退回逐行重试与 DLQ，完整保留单行级死信恢复语义。
		for offset, ownerID := range chunk {
			task := newImageRefTask(h.river, e, start+offset, fmt.Sprintf("owner_id=%s", ownerID))
			if err := h.river.runTaskWithRetry(task, replayPayload{
				OwnerID: ownerID.String(),
				RefType: refType.String(),
			}, func() error {
				return DeleteOwnerRefs(h.river.db, refType, ownerID)
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *eventHandler) handleInsertBatch(
	e *canal.RowsEvent,
	layout rowLayout,
	qiNiuCfg conf.QiNiu,
	refType image_ref_enum.RefType,
	rebuildByRow func(*gorm.DB, conf.QiNiu, rowSnapshot) error,
	extractPlan func(rowSnapshot) (ownerRefPlan, error),
) error {
	chunk := make([]batchRebuildItem, 0, min(len(e.Rows), maxRefBatchOwners))
	flush := func() error {
		if len(chunk) == 0 {
			return nil
		}
		err := h.flushRebuildChunk(e, qiNiuCfg, refType, rebuildByRow, chunk)
		chunk = chunk[:0]
		return err
	}

	for index, row := range e.Rows {
		snapshot := newRowSnapshot(layout, row)
		payload := replayPayload{Table: e.Table.Name, Row: row}
		plan, err := extractPlan(snapshot)
		if err != nil {
			if flushErr := flush(); flushErr != nil {
				return flushErr
			}
			task := newImageRefTask(h.river, e, index, fmt.Sprintf("owner_id=%s", snapshotIDString(snapshot)))
			if runErr := h.river.runTaskWithRetry(task, payload, func() error {
				return rebuildByRow(h.river.db, qiNiuCfg, snapshot)
			}); runErr != nil {
				return runErr
			}
			continue
		}
		chunk = append(chunk, batchRebuildItem{
			rowIndex: index,
			snapshot: snapshot,
			plan:     plan,
			payload:  payload,
		})
		if len(chunk) >= maxRefBatchOwners {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

func (h *eventHandler) handleUpdateBatch(
	e *canal.RowsEvent,
	layout rowLayout,
	qiNiuCfg conf.QiNiu,
	refType image_ref_enum.RefType,
	rebuildByRow func(*gorm.DB, conf.QiNiu, rowSnapshot) error,
	extractPlan func(rowSnapshot) (ownerRefPlan, error),
) error {
	chunk := make([]batchRebuildItem, 0, min(len(e.Rows)/2, maxRefBatchOwners))
	flush := func() error {
		if len(chunk) == 0 {
			return nil
		}
		err := h.flushRebuildChunk(e, qiNiuCfg, refType, rebuildByRow, chunk)
		chunk = chunk[:0]
		return err
	}

	for i := 1; i < len(e.Rows); i += 2 {
		before := newRowSnapshot(layout, e.Rows[i-1])
		after := newRowSnapshot(layout, e.Rows[i])
		if !shouldRebuildOnUpdate(e.Table.Name, before, after) {
			continue
		}
		rowIndex := i / 2
		payload := replayPayload{Table: e.Table.Name, Before: e.Rows[i-1], After: e.Rows[i]}
		plan, err := extractPlan(after)
		if err != nil {
			if flushErr := flush(); flushErr != nil {
				return flushErr
			}
			task := newImageRefTask(h.river, e, rowIndex, fmt.Sprintf("owner_id=%s", snapshotIDString(after)))
			if runErr := h.river.runTaskWithRetry(task, payload, func() error {
				return rebuildByRow(h.river.db, qiNiuCfg, after)
			}); runErr != nil {
				return runErr
			}
			continue
		}
		chunk = append(chunk, batchRebuildItem{
			rowIndex: rowIndex,
			snapshot: after,
			plan:     plan,
			payload:  payload,
		})
		if len(chunk) >= maxRefBatchOwners {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

func (h *eventHandler) flushRebuildChunk(
	e *canal.RowsEvent,
	qiNiuCfg conf.QiNiu,
	refType image_ref_enum.RefType,
	rebuildByRow func(*gorm.DB, conf.QiNiu, rowSnapshot) error,
	chunk []batchRebuildItem,
) error {
	if len(chunk) == 1 {
		item := chunk[0]
		task := newImageRefTask(h.river, e, item.rowIndex, fmt.Sprintf("owner_id=%s", item.plan.OwnerID))
		return h.river.runTaskWithRetry(task, item.payload, func() error {
			return replaceOwnerRefs(h.river.db, qiNiuCfg, refType, item.plan.OwnerID, item.plan.Candidates)
		})
	}

	plans := make([]ownerRefPlan, len(chunk))
	for i := range chunk {
		plans[i] = chunk[i].plan
	}
	if err := replaceOwnersRefsBatch(h.river.db, qiNiuCfg, refType, plans); err == nil {
		h.emitBatchSuccess(e, chunk[0].rowIndex, len(chunk))
		return nil
	}

	// 批量提交失败时退回逐行重试与 DLQ，确保故障隔离到单行且死信 payload 完整。
	for _, item := range chunk {
		task := newImageRefTask(h.river, e, item.rowIndex, fmt.Sprintf("owner_id=%s", item.plan.OwnerID))
		if err := h.river.runTaskWithRetry(task, item.payload, func() error {
			return rebuildByRow(h.river.db, qiNiuCfg, item.snapshot)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (h *eventHandler) emitBatchSuccess(e *canal.RowsEvent, firstRowIndex, count int) {
	if h.river == nil {
		return
	}
	if h.river.logOptions.Logger == nil && h.river.logOptions.ClickHouse == nil && strings.TrimSpace(h.river.logOptions.LogConfig.Dir) == "" {
		return
	}
	task := newImageRefTask(h.river, e, firstRowIndex, fmt.Sprintf("batch_owners=%d", count))
	writer.EmitCDCEvent(h.river.logOptions, writer.CdcEventInput{
		Level:       "info",
		Message:     "image_ref_river 批量同步成功",
		CdcJobID:    task.CdcJobID,
		Stream:      task.Stream,
		SourceTable: task.SourceTable,
		Action:      task.Action,
		TargetKey:   task.TargetKey,
		RetryCount:  0,
		Result:      "success",
	})
}

func (h *eventHandler) enqueuePos(saver posSaver) error {
	if h.river == nil || h.river.syncCh == nil {
		return nil
	}
	if h.river.ctx == nil {
		select {
		case h.river.syncCh <- saver:
		default:
		}
		return nil
	}
	select {
	case h.river.syncCh <- saver:
	case <-h.river.ctx.Done():
	}
	return h.river.ctx.Err()
}

// OnRotate 处理 binlog 切换事件：立即落盘新位点。
func (h *eventHandler) OnRotate(_ *replication.EventHeader, e *replication.RotateEvent) error {
	if e == nil {
		return nil
	}
	return h.enqueuePos(posSaver{
		pos:   mysql.Position{Name: string(e.NextLogName), Pos: uint32(e.Position)},
		force: true,
	})
}

func (h *eventHandler) OnTableChanged(_ *replication.EventHeader, _, _ string) error { return nil }

// OnDDL 处理 DDL 语句事件：立即落盘位点。
func (h *eventHandler) OnDDL(_ *replication.EventHeader, nextPos mysql.Position, _ *replication.QueryEvent) error {
	return h.enqueuePos(posSaver{pos: nextPos, force: true})
}

// OnXID 处理事务提交事件：推进暂存位点，由 syncLoop 定时或停机落盘。
func (h *eventHandler) OnXID(_ *replication.EventHeader, nextPos mysql.Position) error {
	return h.enqueuePos(posSaver{pos: nextPos})
}

func (h *eventHandler) OnGTID(_ *replication.EventHeader, _ mysql.BinlogGTIDEvent) error {
	return nil
}
func (h *eventHandler) OnPosSynced(_ *replication.EventHeader, _ mysql.Position, _ mysql.GTIDSet, _ bool) error {
	return nil
}
func (h *eventHandler) OnRowsQueryEvent(_ *replication.RowsQueryEvent) error { return nil }

// String 返回事件处理器名称
func (h *eventHandler) String() string {
	return "ImageRefRiverEventHandler"
}

// tableHandler 根据表名映射：图片引用类型 + 单行重建函数 + 批量提取函数
func tableHandler(table string) (
	image_ref_enum.RefType,
	func(*gorm.DB, conf.QiNiu, rowSnapshot) error,
	func(rowSnapshot) (ownerRefPlan, error),
	bool,
) {
	switch table {
	case "article_models":
		return image_ref_enum.RefTypeArticle, RebuildArticleRefsByRow, extractArticleRefPlan, true
	case "user_models":
		return image_ref_enum.RefTypeUser, RebuildUserRefsByRow, extractUserRefPlan, true
	case "banner_models":
		return image_ref_enum.RefTypeBanner, RebuildBannerRefsByRow, extractBannerRefPlan, true
	case "favorite_models":
		return image_ref_enum.RefTypeFavorite, RebuildFavoriteRefsByRow, extractFavoriteRefPlan, true
	default:
		return 0, nil, nil, false
	}
}

func shouldRebuildOnUpdate(table string, before rowSnapshot, after rowSnapshot) bool {
	beforeDeleted := before.IsDeleted()
	afterDeleted := after.IsDeleted()
	if beforeDeleted != afterDeleted {
		return true
	}
	if afterDeleted {
		return false
	}
	switch table {
	case "article_models":
		return !before.EqualString(after, "content") || !before.EqualString(after, "cover")
	case "user_models":
		return !before.EqualString(after, "avatar")
	case "banner_models":
		return !before.EqualString(after, "cover")
	case "favorite_models":
		return !before.EqualString(after, "cover")
	default:
		return true
	}
}

// extractRowIDs 从 binlog 行数据中提取所有主键 ID（去重）
func extractRowIDs(e *canal.RowsEvent) []ctype.ID {
	// 找到 id 列的索引位置
	index := findIDColumnIndex(e)
	if index < 0 {
		return nil
	}

	result := make([]ctype.ID, 0, len(e.Rows))
	seen := make(map[ctype.ID]struct{}, len(e.Rows)) // 去重

	// 遍历每一行数据，提取 ID
	for _, row := range e.Rows {
		id, ok := rowValueToID(row[index])
		if !ok {
			continue
		}
		// 已存在则跳过
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	return result
}

// findIDColumnIndex 查找表中 id 列的索引
func findIDColumnIndex(e *canal.RowsEvent) int {
	for index, column := range e.Table.Columns {
		if column.Name == "id" {
			return index
		}
	}
	return -1
}

// rowValueToID 将 binlog 中的字段值转换为业务 ID 类型
func rowValueToID(value any) (ctype.ID, bool) {
	var id ctype.ID
	// 扫描值到自定义 ID 类型
	if err := id.Scan(value); err != nil || id.IsZero() {
		return "", false
	}
	return id, true
}

func buildImageRefCDCJobID(e *canal.RowsEvent, pos mysql.Position, rowIndex int) string {
	return fmt.Sprintf("%s:%s.%s:%s:%d:%d", "image_ref_river", e.Table.Schema, e.Table.Name, pos.Name, pos.Pos, rowIndex)
}

func newImageRefTask(river *River, e *canal.RowsEvent, rowIndex int, targetKey string) imageRefTask {
	pos := mysql.Position{}
	if river != nil && river.canal != nil {
		pos = river.canal.SyncedPosition()
	}
	if e != nil && e.Header != nil && e.Header.LogPos > 0 {
		pos.Pos = uint32(e.Header.LogPos)
	}
	return imageRefTask{
		CdcJobID:    buildImageRefCDCJobID(e, pos, rowIndex),
		Stream:      "image_ref_river",
		SourceTable: e.Table.Schema + "." + e.Table.Name,
		Action:      e.Action,
		TargetKey:   targetKey,
	}
}

func snapshotIDString(snapshot rowSnapshot) string {
	id, err := snapshot.ID()
	if err != nil {
		return "0"
	}
	return fmt.Sprintf("%s", id)
}

// runTaskWithRetry 带重试地执行一次重建；重试耗尽后把**原始 payload** 写进死信。
//
// payload 的类型是 any 而不是 map[string]any：写入端要能直接传 replayPayload
// （与重投端共用同一个结构体，见 payload.go 的说明）。
func (r *River) runTaskWithRetry(task imageRefTask, payload any, runner func() error) error {
	maxAttempts := r.cfg.Retry.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 2
	}
	delay := time.Duration(r.cfg.Retry.DelayMS) * time.Millisecond
	if delay <= 0 {
		delay = 200 * time.Millisecond
	}
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		lastErr = runner()
		if lastErr == nil {
			writer.EmitCDCEvent(r.logOptions, writer.CdcEventInput{
				Level:       "info",
				Message:     "image_ref_river 同步成功",
				CdcJobID:    task.CdcJobID,
				Stream:      task.Stream,
				SourceTable: task.SourceTable,
				Action:      task.Action,
				TargetKey:   task.TargetKey,
				RetryCount:  attempt - 1,
				Result:      "success",
			})
			return nil
		}
		if attempt >= maxAttempts {
			break
		}
		writer.EmitCDCEvent(r.logOptions, writer.CdcEventInput{
			Level:        "warn",
			Message:      "image_ref_river 同步失败，准备重试",
			ErrorCode:    "IMAGE_REF_RIVER_RETRY",
			ErrorMessage: lastErr.Error(),
			ErrorType:    "db_error",
			CdcJobID:     task.CdcJobID,
			Stream:       task.Stream,
			SourceTable:  task.SourceTable,
			Action:       task.Action,
			TargetKey:    task.TargetKey,
			RetryCount:   attempt,
			Result:       "retry",
		})
		time.Sleep(delay)
	}

	if err := deadletter.SaveBatch(r.db, []deadletter.Item{{
		Stream:      task.Stream,
		CdcJobID:    task.CdcJobID,
		SourceTable: task.SourceTable,
		Action:      task.Action,
		TargetKey:   task.TargetKey,
		Payload:     payload,
		RetryCount:  maxAttempts - 1,
		Status:      "pending",
		ErrorCode:   "IMAGE_REF_RIVER_FAILED",
		ErrorMsg:    lastErr.Error(),
	}}); err != nil {
		return err
	}

	writer.EmitCDCEvent(r.logOptions, writer.CdcEventInput{
		Level:        "error",
		Message:      "image_ref_river 同步失败，已转入 DLQ",
		ErrorCode:    "IMAGE_REF_RIVER_DLQ",
		ErrorMessage: lastErr.Error(),
		ErrorType:    "db_error",
		CdcJobID:     task.CdcJobID,
		Stream:       task.Stream,
		SourceTable:  task.SourceTable,
		Action:       task.Action,
		TargetKey:    task.TargetKey,
		RetryCount:   maxAttempts - 1,
		Result:       "dlq",
	})
	return nil
}
