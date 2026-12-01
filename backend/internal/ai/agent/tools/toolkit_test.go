package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/conf"
	"myblogx/internal/ai/agent/tools"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/safego"

	"github.com/cloudwego/eino/components/tool"
)

func TestExtractMarkdownHeadings_MatchesFrontendSlugRules(t *testing.T) {
	md := strings.Join([]string{
		"# 第一章：架构设计",
		"普通正文",
		"```go",
		"# 代码块里的注释不是标题",
		"## 也不是标题",
		"```",
		"## 1.2 KV Cache & 并发",
		"### 重复小节",
		"### 重复小节",
		"#### 四级标题不收录",
		"## !!!",
	}, "\n")

	got := tools.ExtractMarkdownHeadings(md)
	if len(got) != 5 {
		t.Fatalf("应提取 5 个 H1–H3 标题，得到 %d: %+v", len(got), got)
	}

	want := []tools.Heading{
		{Level: 1, Title: "第一章：架构设计", ID: "第一章-架构设计"},
		{Level: 2, Title: "1.2 KV Cache & 并发", ID: "1-2-kv-cache-并发"},
		{Level: 3, Title: "重复小节", ID: "重复小节"},
		{Level: 3, Title: "重复小节", ID: "重复小节-2"},
		{Level: 2, Title: "!!!", ID: "section-5"},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("heading[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestToolkit_AllReadOnlyToolsSanitizedAndAlphabetical(t *testing.T) {
	articleID := ctype.NewID(10001)
	authorID := ctype.NewID(20001)
	colID := ctype.NewID(30001)

	tk := tools.NewToolkit(tools.ReadPorts{
		SearchArticles: func(_ context.Context, query, tag, sort string, limit int) ([]tools.ArticleBrief, error) {
			if limit > 10 {
				t.Errorf("search_articles limit 未限制 <= 10: %d", limit)
			}
			if query == "不存在的冷门词" {
				return nil, nil
			}
			return []tools.ArticleBrief{
				{
					ID:         articleID,
					Title:      "eino Graph 实战",
					Abstract:   "构建确定性智能体编排",
					AuthorName: "博主小明",
					Tags:       []string{"Go", "AI"},
					ViewCount:  321,
					URL:        "/article/" + articleID.String(),
				},
			}, nil
		},
		GetPublicArticle: func(_ context.Context, id ctype.ID) (*tools.PublicArticle, error) {
			if id != articleID {
				return nil, errors.New("not found")
			}
			return &tools.PublicArticle{
				ID:         articleID,
				Title:      "eino Graph 实战",
				Abstract:   "构建确定性智能体编排",
				AuthorName: "博主小明",
				Content:    "# 概览\n正文\n## 路由设计\n内容",
				URL:        "/article/" + articleID.String(),
			}, nil
		},
		SearchAuthors: func(_ context.Context, keyword string, limit int) ([]tools.PublicAuthor, error) {
			if keyword == "幽灵作者" {
				return nil, nil
			}
			return []tools.PublicAuthor{
				{
					ID:           authorID,
					Nickname:     "博主小明",
					Abstract:     "写 Go 和 Vue 的开发者",
					ArticleCount: 12,
					ProfileURL:   "/users/" + authorID.String(),
				},
			}, nil
		},
		GetAuthorArticles: func(_ context.Context, uid ctype.ID, limit int) ([]tools.ArticleBrief, error) {
			if limit > 10 {
				t.Errorf("get_author_articles limit 未限制 <= 10: %d", limit)
			}
			if uid != authorID {
				return nil, nil
			}
			return []tools.ArticleBrief{
				{ID: articleID, Title: "eino Graph 实战", URL: "/article/" + articleID.String()},
			}, nil
		},
		ListCollections: func(_ context.Context, kind string, limit int) ([]tools.PublicCollection, error) {
			return []tools.PublicCollection{
				{
					ID:           colID,
					Kind:         kind,
					Title:        "Go 后端架构专栏",
					Description:  "从零搭建个人博客后端",
					ArticleCount: 8,
					URL:          "/collections/" + colID.String(),
				},
			}, nil
		},
		GetCollectionOutline: func(_ context.Context, kind string, id ctype.ID) (*tools.PublicCollectionOutline, error) {
			if id != colID {
				return nil, errors.New("not found")
			}
			return &tools.PublicCollectionOutline{
				ID:           colID,
				Kind:         kind,
				Title:        "Go 后端架构专栏",
				Description:  "从零搭建个人博客后端",
				ArticleCount: 1,
				URL:          "/collections/" + colID.String(),
				Tree: []tools.CollectionOutlineNode{
					{
						Kind:  "folder",
						Title: "第一章",
						Children: []tools.CollectionOutlineNode{
							{
								Kind:      "article",
								Title:     "eino Graph 实战",
								ArticleID: articleID,
								URL:       "/article/" + articleID.String(),
							},
						},
					},
				},
			}, nil
		},
		ListTags: func(_ context.Context, limit int) ([]string, error) {
			return []string{"Go", "AI", "Vue"}, nil
		},
		GetHotArticles: func(_ context.Context, limit int) ([]tools.ArticleBrief, error) {
			return []tools.ArticleBrief{
				{ID: articleID, Title: "eino Graph 实战", ViewCount: 321, URL: "/article/" + articleID.String()},
			}, nil
		},
	}, 45*time.Second)

	// 传入乱序白名单，输出必须按工具名字典序固定（KV Cache 字节级稳定前提）
	shuffled := []string{
		conf.AIAgentToolSearchAuthors,
		conf.AIAgentToolListTags,
		conf.AIAgentToolSearchArticles,
		conf.AIAgentToolGetHotArticles,
		conf.AIAgentToolGetCollectionOutline,
		conf.AIAgentToolListCollections,
		conf.AIAgentToolGetAuthorArticles,
		conf.AIAgentToolGetArticleOutline,
	}
	baseTools, infos, err := tk.Tools(shuffled)
	if err != nil {
		t.Fatalf("Tools 构造失败: %v", err)
	}
	if len(baseTools) != 8 || len(infos) != 8 {
		t.Fatalf("期望 8 个只读工具，得到 %d / %d", len(baseTools), len(infos))
	}
	for i := 1; i < len(infos); i++ {
		if infos[i-1].Name >= infos[i].Name {
			t.Fatalf("工具清单未按严格字典序排列: %s >= %s", infos[i-1].Name, infos[i].Name)
		}
	}

	byName := make(map[string]tool.InvokableTool, len(baseTools))
	for i, bt := range baseTools {
		byName[infos[i].Name] = bt.(tool.InvokableTool)
	}

	ctx := context.Background()

	// 1. search_articles 正常与空结果回注
	out, err := byName[conf.AIAgentToolSearchArticles].InvokableRun(ctx, `{"query":"eino","limit":99}`)
	if err != nil || !strings.Contains(out, "eino Graph 实战") {
		t.Fatalf("search_articles 异常: out=%q err=%v", out, err)
	}
	emptyOut, err := byName[conf.AIAgentToolSearchArticles].InvokableRun(ctx, `{"query":"不存在的冷门词"}`)
	if err != nil || !strings.Contains(emptyOut, "未找到") {
		t.Fatalf("search_articles 空结果应返回可读提示而非报错: out=%q err=%v", emptyOut, err)
	}
	badArgOut, err := byName[conf.AIAgentToolSearchArticles].InvokableRun(ctx, `{}`)
	if err != nil || !strings.Contains(badArgOut, "query") {
		t.Fatalf("search_articles 缺参应返回可读提示: out=%q err=%v", badArgOut, err)
	}

	// 2. get_article_outline
	outlineOut, err := byName[conf.AIAgentToolGetArticleOutline].InvokableRun(ctx, `{"article_id":"`+articleID.String()+`"}`)
	if err != nil || !strings.Contains(outlineOut, "路由设计") || !strings.Contains(outlineOut, "概览") {
		t.Fatalf("get_article_outline 异常: out=%q err=%v", outlineOut, err)
	}
	hiddenOut, err := byName[conf.AIAgentToolGetArticleOutline].InvokableRun(ctx, `{"article_id":"999999"}`)
	if err != nil || !strings.Contains(hiddenOut, "未找到") {
		t.Fatalf("不可见文章应返回清晰提示: out=%q err=%v", hiddenOut, err)
	}

	// 3. search_authors 严格脱敏（严禁出现 email/phone/ip/password 等键）
	authorOut, err := byName[conf.AIAgentToolSearchAuthors].InvokableRun(ctx, `{"keyword":"小明"}`)
	if err != nil || !strings.Contains(authorOut, "博主小明") || !strings.Contains(authorOut, "/users/"+authorID.String()) {
		t.Fatalf("search_authors 异常: out=%q err=%v", authorOut, err)
	}
	var authorPayload map[string]any
	if unmarshalErr := json.Unmarshal([]byte(authorOut), &authorPayload); unmarshalErr != nil {
		t.Fatalf("search_authors 输出不是合法 JSON: %v", unmarshalErr)
	}
	for _, forbidden := range []string{"email", "phone", "mobile", "ip", "password", "role"} {
		if strings.Contains(strings.ToLower(authorOut), `"`+forbidden+`"`) {
			t.Fatalf("search_authors 禁止泄露私密字段 %q: %s", forbidden, authorOut)
		}
	}

	// 4. get_author_articles
	aaOut, err := byName[conf.AIAgentToolGetAuthorArticles].InvokableRun(ctx, `{"user_id":"`+authorID.String()+`","limit":50}`)
	if err != nil || !strings.Contains(aaOut, "eino Graph 实战") {
		t.Fatalf("get_author_articles 异常: out=%q err=%v", aaOut, err)
	}

	// 5. list_collections & 非法 kind 提示
	colOut, err := byName[conf.AIAgentToolListCollections].InvokableRun(ctx, `{"kind":"collection"}`)
	if err != nil || !strings.Contains(colOut, "Go 后端架构专栏") {
		t.Fatalf("list_collections 异常: out=%q err=%v", colOut, err)
	}
	badKindOut, err := byName[conf.AIAgentToolListCollections].InvokableRun(ctx, `{"kind":"secret"}`)
	if err != nil || !strings.Contains(badKindOut, "collection") {
		t.Fatalf("非法 kind 应返回可读提示: out=%q err=%v", badKindOut, err)
	}

	// 6. get_collection_outline
	coOut, err := byName[conf.AIAgentToolGetCollectionOutline].InvokableRun(ctx, `{"kind":"collection","id":"`+colID.String()+`"}`)
	if err != nil || !strings.Contains(coOut, "第一章") || !strings.Contains(coOut, "eino Graph 实战") {
		t.Fatalf("get_collection_outline 异常: out=%q err=%v", coOut, err)
	}

	// 7. list_tags & get_hot_articles
	tagsOut, err := byName[conf.AIAgentToolListTags].InvokableRun(ctx, `{"limit":10}`)
	if err != nil || !strings.Contains(tagsOut, "Go") || !strings.Contains(tagsOut, "Vue") {
		t.Fatalf("list_tags 异常: out=%q err=%v", tagsOut, err)
	}
	hotOut, err := byName[conf.AIAgentToolGetHotArticles].InvokableRun(ctx, `{"limit":5}`)
	if err != nil || !strings.Contains(hotOut, "eino Graph 实战") {
		t.Fatalf("get_hot_articles 异常: out=%q err=%v", hotOut, err)
	}
}

func TestToolkit_SingleflightAndScopePartitionedCache(t *testing.T) {
	var hits atomic.Int32
	var scope atomic.Value
	scope.Store("all")

	tk := tools.NewToolkit(tools.ReadPorts{
		ListTags: func(_ context.Context, _ int) ([]string, error) {
			hits.Add(1)
			time.Sleep(30 * time.Millisecond)
			if scope.Load().(string) == "admin_only" {
				return []string{"AdminTag"}, nil
			}
			return []string{"Go", "AI"}, nil
		},
		CacheScope: func() string {
			return scope.Load().(string)
		},
	}, 2*time.Second)

	baseTools, _, err := tk.Tools([]string{conf.AIAgentToolListTags})
	if err != nil {
		t.Fatalf("Tools 失败: %v", err)
	}
	listTags := baseTools[0].(tool.InvokableTool)

	// 20 个并发请求打同一热门查询，singleflight + 短缓存应合并为 1 次底层调用
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		safego.Go(nil, func() {
			defer wg.Done()
			out, runErr := listTags.InvokableRun(context.Background(), `{"limit":20}`)
			if runErr != nil || !strings.Contains(out, "Go") {
				t.Errorf("并发读标签异常: out=%q err=%v", out, runErr)
			}
		})
	}
	wg.Wait()

	if got := hits.Load(); got != 1 {
		t.Fatalf("20 个并发同参请求应合并为 1 次底层查询，实际 %d 次", got)
	}

	// 切换站点可见性作用域（如后台关闭 show_non_admin_articles），必须命中新分区而不是读旧缓存
	scope.Store("admin_only")
	out, err := listTags.InvokableRun(context.Background(), `{"limit":20}`)
	if err != nil || !strings.Contains(out, "AdminTag") {
		t.Fatalf("作用域切换后应读取新数据: out=%q err=%v", out, err)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("作用域切换后应触发第 2 次底层查询，实际 %d 次", got)
	}
}
