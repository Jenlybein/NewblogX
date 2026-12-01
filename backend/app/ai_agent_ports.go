package app

import (
	"context"
	"strings"

	"myblogx/internal/ai/agent"
	"myblogx/internal/ai/agent/tools"
	"myblogx/internal/ai/domain"
	articledomain "myblogx/internal/article/domain"
	"myblogx/internal/article/domain/collection"
	"myblogx/internal/article/domain/outline"
	"myblogx/internal/article/domain/project"
	"myblogx/internal/kernel/ctype"
	searchdomain "myblogx/internal/search/domain"
)

// buildAgentReadPorts 将站内既有公开读面（ES 搜索 / ArticleService / UserService / TagReader）
// 适配为智能体只读工具箱的窄端口，强制匿名公开可见口径并严格脱敏（archcheck R11）。
func buildAgentReadPorts(
	infra *Infra,
	searcher domain.Searcher,
	tags domain.TagReader,
	articleLoader agent.PublicArticleReader,
) tools.ReadPorts {
	onlyAdmin := onlyAdminAuthors(infra.Effective)

	return tools.ReadPorts{
		CacheScope: func() string {
			if onlyAdmin() {
				return "admin-only"
			}
			return "all"
		},
		SkipPublicArticleCache: articleLoader != nil,

		SearchArticles: func(ctx context.Context, query, tag, sortKey string, limit int) ([]tools.ArticleBrief, error) {
			if searcher == nil || infra.ESClient == nil {
				return nil, nil
			}
			req := searchdomain.Request{
				PageInfo: searchdomain.PageInfo{
					Page:  1,
					Limit: limit,
				},
				Type:     1,
				Sort:     mapAgentSearchSort(sortKey),
				PageMode: searchdomain.PageModeHasMore,
				Key:      query,
			}
			if tag != "" {
				req.LegacyTagList = []string{tag}
			}
			resp, err := searcher.Search(ctx, req)
			if err != nil {
				return nil, err
			}
			return projectSearchItems(resp.List, limit), nil
		},

		GetPublicArticle: func(ctx context.Context, id ctype.ID) (*tools.PublicArticle, error) {
			if articleLoader != nil {
				art, err := articleLoader.ReadPublicArticle(ctx, id)
				if err != nil || art == nil {
					return nil, err
				}
				return &tools.PublicArticle{
					ID:         art.ID,
					Title:      art.Title,
					Abstract:   art.Abstract,
					Content:    art.Content,
					AuthorName: art.Author,
					Tags:       art.Tags,
					ViewCount:  art.ViewCount,
					URL:        "/article/" + art.ID.String(),
				}, nil
			}
			if infra.ArticleService == nil {
				return nil, nil
			}
			// 兜底：强制匿名 Viewer{} + onlyAdmin() + IsPubliclyVisible()，绝不泄露草稿或隐藏文章。
			view, err := infra.ArticleService.Detail(ctx, id, articledomain.Anonymous(), onlyAdmin())
			if err != nil || view == nil || !view.Article.IsPubliclyVisible() {
				return nil, err
			}
			tagTitles := make([]string, 0, len(view.Tags))
			for _, t := range view.Tags {
				if title := strings.TrimSpace(t.Title); title != "" {
					tagTitles = append(tagTitles, title)
				}
			}
			return &tools.PublicArticle{
				ID:         view.Article.ID(),
				Title:      view.Article.Title(),
				Abstract:   view.Article.Abstract(),
				Content:    view.Article.Content(),
				AuthorName: view.Author.Nickname,
				Tags:       tagTitles,
				ViewCount:  view.Article.Counters().View,
				URL:        "/article/" + view.Article.ID().String(),
			}, nil
		},

		SearchAuthors: func(ctx context.Context, keyword string, limit int) ([]tools.PublicAuthor, error) {
			if infra.UserService == nil {
				return nil, nil
			}
			// SearchUsers 仅返回 StatusActive 且只含公开字段，天然零 PII（无邮箱/手机/IP）。
			users, _, err := infra.UserService.SearchUsers(ctx, keyword, 1, limit)
			if err != nil {
				return nil, err
			}
			out := make([]tools.PublicAuthor, 0, len(users))
			for _, u := range users {
				articleCount := countAuthorPublicArticles(ctx, infra, searcher, u.ID, onlyAdmin())
				out = append(out, tools.PublicAuthor{
					ID:           u.ID,
					Nickname:     u.Nickname,
					Abstract:     u.Abstract,
					ArticleCount: articleCount,
					ProfileURL:   "/users/" + u.ID.String(),
				})
			}
			return out, nil
		},

		GetAuthorArticles: func(ctx context.Context, userID ctype.ID, limit int) ([]tools.ArticleBrief, error) {
			if searcher != nil && infra.ESClient != nil {
				resp, err := searcher.Search(ctx, searchdomain.Request{
					PageInfo: searchdomain.PageInfo{Page: 1, Limit: limit},
					Type:     3,
					Sort:     2,
					PageMode: searchdomain.PageModeHasMore,
					AuthorID: userID,
				})
				if err == nil {
					return projectSearchItems(resp.List, limit), nil
				}
			}
			if infra.ArticleService == nil {
				return nil, nil
			}
			uid := userID
			views, _, err := infra.ArticleService.List(
				ctx,
				articledomain.Filter{AuthorID: &uid, OnlyPublic: true},
				articledomain.Page{Offset: 0, Limit: limit},
				articledomain.Viewer{},
			)
			if err != nil {
				return nil, err
			}
			adminOnly := onlyAdmin()
			out := make([]tools.ArticleBrief, 0, len(views))
			for _, v := range views {
				if v == nil || (adminOnly && !v.Author.Admin) {
					continue
				}
				tagTitles := make([]string, 0, len(v.Tags))
				for _, t := range v.Tags {
					tagTitles = append(tagTitles, t.Title)
				}
				out = append(out, tools.ArticleBrief{
					ID:         v.Article.ID(),
					Title:      v.Article.Title(),
					Abstract:   v.Article.Abstract(),
					AuthorName: v.Author.Nickname,
					Tags:       tagTitles,
					ViewCount:  v.Article.Counters().View,
					URL:        "/article/" + v.Article.ID().String(),
				})
			}
			return out, nil
		},

		ListCollections: func(ctx context.Context, kind string, limit int) ([]tools.PublicCollection, error) {
			if infra.ArticleService == nil {
				return nil, nil
			}
			page := articledomain.Page{Offset: 0, Limit: limit}
			if kind == "project" {
				cards, _, err := infra.ArticleService.ListProjectCards(ctx, onlyAdmin(), page)
				if err != nil {
					return nil, err
				}
				out := make([]tools.PublicCollection, 0, len(cards))
				for _, c := range cards {
					out = append(out, tools.PublicCollection{
						ID:           c.ID,
						Kind:         "project",
						Title:        c.Title,
						Description:  c.Description,
						ArticleCount: c.ArticleCount,
						URL:          "/projects/" + c.ID.String(),
					})
				}
				return out, nil
			}
			cards, _, err := infra.ArticleService.ListCollectionCards(ctx, onlyAdmin(), page)
			if err != nil {
				return nil, err
			}
			out := make([]tools.PublicCollection, 0, len(cards))
			for _, c := range cards {
				out = append(out, tools.PublicCollection{
					ID:           c.ID,
					Kind:         "collection",
					Title:        c.Title,
					Description:  c.Description,
					ArticleCount: c.ArticleCount,
					URL:          "/collections/" + c.ID.String(),
				})
			}
			return out, nil
		},

		GetCollectionOutline: func(ctx context.Context, kind string, id ctype.ID) (*tools.PublicCollectionOutline, error) {
			if infra.ArticleService == nil {
				return nil, nil
			}
			if kind == "project" {
				detail, err := infra.ArticleService.ProjectDetail(ctx, project.ID(id), articledomain.Viewer{}, onlyAdmin())
				if err != nil || detail == nil || detail.Project == nil {
					return nil, err
				}
				return &tools.PublicCollectionOutline{
					ID:           detail.Project.ID(),
					Kind:         "project",
					Title:        detail.Project.Title(),
					Description:  detail.Project.Description(),
					ArticleCount: detail.ArticleCount,
					URL:          "/projects/" + detail.Project.ID().String(),
					Tree:         projectOutlineNodes(detail.Tree),
				}, nil
			}
			detail, err := infra.ArticleService.CollectionDetail(ctx, collection.ID(id), articledomain.Viewer{}, onlyAdmin())
			if err != nil || detail == nil || detail.Collection == nil {
				return nil, err
			}
			return &tools.PublicCollectionOutline{
				ID:           detail.Collection.ID(),
				Kind:         "collection",
				Title:        detail.Collection.Title(),
				Description:  detail.Collection.Description(),
				ArticleCount: detail.ArticleCount,
				URL:          "/collections/" + detail.Collection.ID().String(),
				Tree:         projectOutlineNodes(detail.Tree),
			}, nil
		},

		ListTags: func(ctx context.Context, limit int) ([]string, error) {
			if tags == nil {
				return nil, nil
			}
			titles, err := tags.TagTitles(ctx)
			if err != nil {
				return nil, err
			}
			if limit > 0 && len(titles) > limit {
				titles = titles[:limit]
			}
			return titles, nil
		},

		GetHotArticles: func(ctx context.Context, limit int) ([]tools.ArticleBrief, error) {
			seen := make(map[ctype.ID]struct{}, limit)
			out := make([]tools.ArticleBrief, 0, limit)

			if infra.ArticleService != nil {
				cards, err := infra.ArticleService.ListHotTopCards(ctx, onlyAdmin())
				if err == nil {
					for _, c := range cards {
						if len(out) >= limit {
							break
						}
						seen[c.ArticleID] = struct{}{}
						out = append(out, tools.ArticleBrief{
							ID:         c.ArticleID,
							Title:      c.Title,
							Abstract:   c.Abstract,
							AuthorName: c.AuthorNickname,
							ViewCount:  c.ViewCount,
							URL:        "/article/" + c.ArticleID.String(),
						})
					}
				}
			}

			// 若首页置顶不足 limit 且 ES 可用，按高阅读公开文章补足。
			if len(out) < limit && searcher != nil && infra.ESClient != nil {
				resp, err := searcher.Search(ctx, searchdomain.Request{
					PageInfo: searchdomain.PageInfo{Page: 1, Limit: limit},
					Type:     1,
					Sort:     6, // 浏览量降序
					PageMode: searchdomain.PageModeHasMore,
				})
				if err == nil {
					for _, item := range projectSearchItems(resp.List, limit) {
						if len(out) >= limit {
							break
						}
						if _, dup := seen[item.ID]; dup {
							continue
						}
						seen[item.ID] = struct{}{}
						out = append(out, item)
					}
				}
			}
			return out, nil
		},
	}
}

func mapAgentSearchSort(sortKey string) int8 {
	switch sortKey {
	case "latest":
		return 2
	case "comment":
		return 3
	case "digg":
		return 4
	case "favor":
		return 5
	case "views":
		return 6
	default:
		return 1
	}
}

func projectSearchItems(list []searchdomain.Item, limit int) []tools.ArticleBrief {
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	out := make([]tools.ArticleBrief, 0, len(list))
	for _, item := range list {
		tagTitles := make([]string, 0, len(item.Tags))
		for _, t := range item.Tags {
			if title := strings.TrimSpace(t.Title); title != "" {
				tagTitles = append(tagTitles, title)
			}
		}
		authorName := item.Author.Nickname
		if authorName == "" {
			authorName = item.UserNickname
		}
		out = append(out, tools.ArticleBrief{
			ID:         item.ID,
			Title:      item.Title,
			Abstract:   item.Abstract,
			AuthorName: authorName,
			Tags:       tagTitles,
			ViewCount:  item.ViewCount,
			URL:        "/article/" + item.ID.String(),
		})
	}
	return out
}

func projectOutlineNodes(nodes []outline.ViewNode) []tools.CollectionOutlineNode {
	out := make([]tools.CollectionOutlineNode, 0, len(nodes))
	for _, n := range nodes {
		if n.Node == nil {
			continue
		}
		if n.Node.IsArticle() {
			aid := n.Node.ArticleID()
			out = append(out, tools.CollectionOutlineNode{
				Kind:      "article",
				Title:     n.ArticleTitle,
				ArticleID: aid,
				URL:       "/article/" + aid.String(),
			})
			continue
		}
		out = append(out, tools.CollectionOutlineNode{
			Kind:     "folder",
			Title:    n.Node.Title(),
			Children: projectOutlineNodes(n.Children),
		})
	}
	return out
}

func countAuthorPublicArticles(
	ctx context.Context,
	infra *Infra,
	searcher domain.Searcher,
	userID ctype.ID,
	adminOnly bool,
) int {
	if searcher != nil && infra.ESClient != nil {
		resp, err := searcher.Search(ctx, searchdomain.Request{
			PageInfo: searchdomain.PageInfo{Page: 1, Limit: 1},
			Type:     3,
			PageMode: searchdomain.PageModeCount,
			AuthorID: userID,
		})
		if err == nil && resp.Pagination.Total != nil {
			return *resp.Pagination.Total
		}
	}
	if infra.ArticleService == nil {
		return 0
	}
	uid := userID
	views, total, err := infra.ArticleService.List(
		ctx,
		articledomain.Filter{AuthorID: &uid, OnlyPublic: true},
		articledomain.Page{Offset: 0, Limit: 1},
		articledomain.Viewer{},
	)
	if err != nil {
		return 0
	}
	if adminOnly && len(views) > 0 && views[0] != nil && !views[0].Author.Admin {
		return 0
	}
	return int(total)
}
