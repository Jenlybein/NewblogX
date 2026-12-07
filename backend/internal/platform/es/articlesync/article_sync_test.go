package articlesync

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"myblogx/conf"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/test/testutil"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/elastic/go-elasticsearch/v7"
	"gorm.io/gorm"
)

const mockESRootResp = `{"name":"mock","cluster_name":"mock","version":{"number":"7.17.10"},"tagline":"You Know, for Search"}`

func setupSyncDB(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	if len(models) == 0 {
		models = []any{&UserRow{}, &ArticleRow{}, &TagRow{}, &ArticleTagRow{}}
	}
	db := testutil.SetupSQLite(t, models...)
	testutil.SetConfig(&conf.Config{ES: conf.ES{Index: "article_index"}})
	return db
}

func mustOK(t *testing.T, action string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s失败: %v", action, err)
	}
}

func writeJSON(w http.ResponseWriter, code int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Elastic-Product", "Elasticsearch")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, body)
}

func setupMockES(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{srv.URL}})
	mustOK(t, "创建 mock ES 客户端", err)
	old := testutil.ESClient()
	testutil.SetESClient(client)
	t.Cleanup(func() {
		testutil.SetESClient(old)
		srv.Close()
	})
}

func setupMockESBulk(t *testing.T, onBulk func(w http.ResponseWriter, body string)) {
	t.Helper()
	setupMockES(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			writeJSON(w, 200, mockESRootResp)
		case strings.HasSuffix(r.URL.Path, "/_bulk"):
			raw, _ := io.ReadAll(r.Body)
			if onBulk != nil {
				onBulk(w, string(raw))
				return
			}
			writeJSON(w, 200, `{"took":1,"errors":false,"items":[]}`)
		default:
			writeJSON(w, 404, `{"error":{"reason":"not found"}}`)
		}
	})
}

func setupMockESCollectingBulkDocs(t *testing.T) *[]map[string]any {
	t.Helper()
	docs := make([]map[string]any, 0, 2)
	setupMockESBulk(t, func(w http.ResponseWriter, body string) {
		scanner := bufio.NewScanner(strings.NewReader(body))
		for lineNo := 0; scanner.Scan(); {
			line := scanner.Bytes()
			if strings.TrimSpace(string(line)) == "" {
				continue
			}
			lineNo++
			if lineNo%2 == 0 {
				var doc map[string]any
				mustOK(t, "解析 bulk 文档", json.Unmarshal(line, &doc))
				docs = append(docs, doc)
			}
		}
		writeJSON(w, 200, `{"took":1,"errors":false,"items":[]}`)
	})
	return &docs
}

func requireSinglePartialDoc(t *testing.T, docs []map[string]any) map[string]any {
	t.Helper()
	if len(docs) != 1 {
		t.Fatalf("应更新一篇 ES 文档, got=%d", len(docs))
	}
	docMap, ok := docs[0]["doc"].(map[string]any)
	if !ok {
		t.Fatalf("应使用 partial update 文档结构, got=%#v", docs[0])
	}
	return docMap
}

func assertNoTopFields(t *testing.T, doc map[string]any) {
	t.Helper()
	for _, key := range []string{"top", "admin_top", "author_top"} {
		if _, ok := doc[key]; ok {
			t.Fatalf("ES 文档不应再写置顶字段 %q: %#v", key, doc)
		}
	}
}

func TestUpdateESDocsTags(t *testing.T) {
	db := setupSyncDB(t)
	user := UserRow{Username: "author", Password: "x", Role: enum.RoleUser}
	tagGo := TagRow{Title: "Go", IsEnabled: true}
	tagES := TagRow{Title: "ES", IsEnabled: true}
	mustOK(t, "创建用户", db.Create(&user).Error)
	mustOK(t, "创建标签", db.Create(&tagGo).Error)
	mustOK(t, "创建标签", db.Create(&tagES).Error)
	article := ArticleRow{Title: "t1", Content: "正文", AuthorID: user.ID, PublishStatus: enum.ArticleStatusExamining}
	mustOK(t, "创建文章", db.Create(&article).Error)
	mustOK(t, "写入文章标签", db.Model(&article).Association("Tags").Replace([]TagRow{tagGo, tagES}))

	bulkDocs := setupMockESCollectingBulkDocs(t)
	mustOK(t, "UpdateESDocsTags", UpdateESDocsTags(db, testutil.ESClient(), []ctype.ID{article.ID}))

	docMap := requireSinglePartialDoc(t, *bulkDocs)
	if tags, ok := docMap["tags"].([]any); !ok || len(tags) != 2 {
		t.Fatalf("tags 更新错误: %#v", docMap["tags"])
	}
	if _, ok := docMap["content_parts"]; ok {
		t.Fatalf("UpdateESDocsTags 不应更新正文字段: %#v", docMap)
	}
}

func TestSyncArticleSearchProjectionRefreshesAuthorIsAdmin(t *testing.T) {
	db := setupSyncDB(t)
	author := UserRow{Username: "author", Password: "x", Role: enum.RoleUser, Nickname: "作者", Avatar: "/avatar.png"}
	mustOK(t, "创建作者", db.Create(&author).Error)
	article := ArticleRow{Title: "t1", Content: "正文", AuthorID: author.ID, PublishStatus: enum.ArticleStatusPublished}
	mustOK(t, "创建文章", db.Create(&article).Error)
	mustOK(t, "升级作者为管理员", db.Model(&author).Update("role", enum.RoleAdmin).Error)

	bulkDocs := setupMockESCollectingBulkDocs(t)
	mustOK(t, "按用户行重算文章文档", SyncArticleSearchProjection(db, testutil.ESClient(), ArticleSearchProjectionEvent{
		Type: ArticleSearchProjectionAuthorSnapshot,
		IDs:  []ctype.ID{author.ID},
	}))

	docMap := requireSinglePartialDoc(t, *bulkDocs)
	if got, ok := docMap["author_is_admin"].(bool); !ok || !got {
		t.Fatalf("角色变更后 author_is_admin 应重算为 true, got=%#v", docMap["author_is_admin"])
	}
	if authorDoc, ok := docMap["author"].(map[string]any); !ok || authorDoc["nickname"] != "作者" {
		t.Fatalf("作者快照应一并刷新: %#v", docMap["author"])
	}
	assertNoTopFields(t, docMap)
}

func TestUpdateESDocsByArticleDeltasAuthorChangeRefreshesAuthorIsAdmin(t *testing.T) {
	db := setupSyncDB(t)
	oldAuthor := UserRow{Username: "old", Password: "x", Role: enum.RoleUser}
	newAuthor := UserRow{Username: "new", Password: "x", Role: enum.RoleAdmin, Nickname: "新作者", Avatar: "/new.png"}
	mustOK(t, "创建原作者", db.Create(&oldAuthor).Error)
	mustOK(t, "创建新作者", db.Create(&newAuthor).Error)
	article := ArticleRow{Title: "t1", Content: "正文", AuthorID: oldAuthor.ID, PublishStatus: enum.ArticleStatusPublished}
	mustOK(t, "创建文章", db.Create(&article).Error)

	bulkDocs := setupMockESCollectingBulkDocs(t)
	mustOK(t, "增量更新", UpdateESDocsByArticleDeltas(db, testutil.ESClient(), []ArticleModelDelta{{
		ArticleID: article.ID,
		Changed:   map[string]any{"author_id": newAuthor.ID.String()},
	}}))

	docMap := requireSinglePartialDoc(t, *bulkDocs)
	if docMap["author_id"] != newAuthor.ID.String() {
		t.Fatalf("作者 ID 应更新为新作者, got=%#v", docMap["author_id"])
	}
	if got, ok := docMap["author_is_admin"].(bool); !ok || !got {
		t.Fatalf("换作者后 author_is_admin 应为 true, got=%#v", docMap["author_is_admin"])
	}
	assertNoTopFields(t, docMap)
	if _, ok := docMap["tags"]; ok {
		t.Fatalf("换作者不应更新其他字段: %#v", docMap)
	}
}

func TestSyncESDocsByArticleSnapshots(t *testing.T) {
	db := setupSyncDB(t, &UserRow{}, &CategoryRow{}, &TagRow{}, &ArticleTagRow{})
	admin := UserRow{Username: "admin", Password: "x", Role: enum.RoleAdmin, Nickname: "管理员"}
	author := UserRow{Username: "author", Password: "x", Role: enum.RoleUser, Nickname: "作者", Avatar: "/avatar.png"}
	mustOK(t, "创建管理员", db.Create(&admin).Error)
	mustOK(t, "创建作者", db.Create(&author).Error)
	category := CategoryRow{Title: "后端", UserID: author.ID}
	mustOK(t, "创建分类", db.Create(&category).Error)
	tag := TagRow{Title: "Go", IsEnabled: true}
	mustOK(t, "创建标签", db.Create(&tag).Error)

	articleID := ctype.NewID(301900000000000001)
	mustOK(t, "创建文章标签关系", db.Exec("INSERT INTO article_tag_models(article_id, tag_id) VALUES (?, ?)", articleID, tag.ID).Error)

	bulkDocs := setupMockESCollectingBulkDocs(t)
	mustOK(t, "SyncESDocsByArticleSnapshots", SyncESDocsByArticleSnapshots(db, testutil.ESClient(), []ArticleRowSnapshot{{
		ID: articleID, CreatedAt: time.Now(), UpdatedAt: time.Now(),
		Title: "新文章", Abstract: "摘要", Content: "# 标题\n正文",
		CategoryID: &category.ID, Cover: "/cover.png", AuthorID: author.ID,
		ViewCount: 1, DiggCount: 2, CommentCount: 3, FavorCount: 4,
		CommentsToggle: true, PublishStatus: enum.ArticleStatusPublished, VisibilityStatus: enum.ArticleVisibilityVisible,
	}}))
	if len(*bulkDocs) != 1 {
		t.Fatalf("应写入一篇 ES 文档, got=%d", len(*bulkDocs))
	}
	doc := (*bulkDocs)[0]
	if doc["title"] != "新文章" {
		t.Fatalf("文章标题应直接来自快照, got=%#v", doc["title"])
	}
	if cat, ok := doc["category"].(map[string]any); !ok || cat["title"] != "后端" {
		t.Fatalf("分类快照补齐失败: %#v", doc["category"])
	}
	if auth, ok := doc["author"].(map[string]any); !ok || auth["nickname"] != "作者" {
		t.Fatalf("作者快照补齐失败: %#v", doc["author"])
	}
	if tags, ok := doc["tags"].([]any); !ok || len(tags) != 1 {
		t.Fatalf("标签补齐失败: %#v", doc["tags"])
	}
	if got, ok := doc["author_is_admin"].(bool); !ok || got {
		t.Fatalf("注册用户作者的 author_is_admin 应为 false, got=%#v", doc["author_is_admin"])
	}
	assertNoTopFields(t, doc)
}

func TestUpdateESDocsByArticleDeltasRebuildsMissingDocs(t *testing.T) {
	db := setupSyncDB(t)
	user := UserRow{Username: "author", Password: "x", Role: enum.RoleUser, Nickname: "作者", Avatar: "/avatar.png"}
	mustOK(t, "创建用户", db.Create(&user).Error)
	article := ArticleRow{
		Title: "旧标题", Abstract: "旧摘要", Content: "旧内容", AuthorID: user.ID,
		PublishStatus: enum.ArticleStatusPublished, VisibilityStatus: enum.ArticleVisibilityVisible,
	}
	mustOK(t, "创建文章", db.Create(&article).Error)
	changed := map[string]any{"title": "新标题", "abstract": "新摘要", "content": "新内容"}
	mustOK(t, "更新文章", db.Model(&article).Updates(changed).Error)

	bulkBodies := make([]string, 0, 2)
	setupMockESBulk(t, func(w http.ResponseWriter, payload string) {
		bulkBodies = append(bulkBodies, payload)
		if strings.Contains(payload, `"update"`) {
			writeJSON(w, 200, fmt.Sprintf(`{"took":1,"errors":true,"items":[{"update":{"_id":"%s","status":404,"error":{"type":"document_missing_exception","reason":"missing"}}}]}`, article.ID.String()))
			return
		}
		writeJSON(w, 200, `{"took":1,"errors":false,"items":[{"index":{"_id":"ok","status":201}}]}`)
	})

	mustOK(t, "缺文档时自动回源重建", UpdateESDocsByArticleDeltas(db, testutil.ESClient(), []ArticleModelDelta{{ArticleID: article.ID, Changed: changed}}))
	if len(bulkBodies) != 2 || !strings.Contains(bulkBodies[0], `"update"`) ||
		!strings.Contains(bulkBodies[1], `"index"`) || !strings.Contains(bulkBodies[1], "新标题") {
		t.Fatalf("应先局部 update 再完整 index 重建, got=%v", bulkBodies)
	}
}

func TestSyncESDocsReturnsErrorWhenArticlesMissing(t *testing.T) {
	db := setupSyncDB(t)
	setupMockESBulk(t, nil)

	err := SyncESDocs(db, testutil.ESClient(), []ctype.ID{ctype.NewID(301829212698841088)})
	if err == nil || !strings.Contains(err.Error(), "未加载到任何文章") {
		t.Fatalf("文章不存在时应返回缺失错误, got=%v", err)
	}
}

// 软删在 binlog 里是一次 deleted_at 的 UPDATE：命中软删标记必须发 bulk delete 而非 update。
func TestUpdateESDocsByArticleDeltasDeletesSoftDeletedArticle(t *testing.T) {
	db := setupSyncDB(t, &ArticleRow{})
	var bulkLines []string
	setupMockESBulk(t, func(w http.ResponseWriter, body string) {
		for _, line := range strings.Split(body, "\n") {
			if strings.TrimSpace(line) != "" {
				bulkLines = append(bulkLines, line)
			}
		}
		writeJSON(w, 200, `{"took":1,"errors":false,"items":[]}`)
	})

	articleID := ctype.NewID(301900000000000009)
	mustOK(t, "软删增量", UpdateESDocsByArticleDeltas(db, testutil.ESClient(), []ArticleModelDelta{{
		ArticleID: articleID,
		Changed:   map[string]any{"deleted_at": time.Now()},
	}}))
	if len(bulkLines) != 1 {
		t.Fatalf("软删应产生一次索引删除, got=%d 行: %v", len(bulkLines), bulkLines)
	}
	var meta map[string]json.RawMessage
	mustOK(t, "解析 bulk 元数据", json.Unmarshal([]byte(bulkLines[0]), &meta))
	rawDelete, ok := meta["delete"]
	if !ok {
		t.Fatalf("软删应发 delete 动作: %s", bulkLines[0])
	}
	var detail struct {
		ID string `json:"_id"`
	}
	mustOK(t, "解析 delete 动作", json.Unmarshal(rawDelete, &detail))
	if detail.ID != articleID.String() {
		t.Fatalf("delete _id=%s want=%s", detail.ID, articleID.String())
	}
	if _, ok := meta["update"]; ok {
		t.Fatalf("软删不应再发 update 动作: %s", bulkLines[0])
	}
}
