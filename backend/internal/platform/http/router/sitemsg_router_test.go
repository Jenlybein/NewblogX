package router_test

import (
	"encoding/json"
	"fmt"
	"myblogx/conf"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/kernel/enum/global_notif_enum"
	"myblogx/internal/kernel/enum/message_enum"
	notificationhttp "myblogx/internal/notification/adapter/http"
	notificationmysql "myblogx/internal/notification/adapter/mysql"
	notificationapp "myblogx/internal/notification/app"
	mw "myblogx/internal/platform/http/middleware"
	"myblogx/internal/platform/http/router"
	"myblogx/internal/testkit/schema"
	"myblogx/test/testutil"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

type notifRouterEnv struct {
	engine     *gin.Engine
	admin      *schema.UserRow
	adminToken string
	user       *schema.UserRow
	userToken  string
}

func mustNoErr(t *testing.T, action string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s失败: %v", action, err)
	}
}

func readBizCode(t *testing.T, w *httptest.ResponseRecorder) int {
	t.Helper()
	var body map[string]any
	mustNoErr(t, "解析响应", json.Unmarshal(w.Body.Bytes(), &body))
	return int(body["code"].(float64))
}

func (e notifRouterEnv) doOK(t *testing.T, method, path, token, jsonBody, label string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if jsonBody != "" {
		req = testutil.NewJSONRequest(method, path, jsonBody)
	} else {
		req, _ = http.NewRequest(method, path, nil)
	}
	req.Header.Set("token", token)
	w := httptest.NewRecorder()
	e.engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK || readBizCode(t, w) != 0 {
		t.Fatalf("%s失败, status=%d, body=%s", label, w.Code, w.Body.String())
	}
	return w
}

func setupNotifRouterEnv(t *testing.T, withAdmin bool) notifRouterEnv {
	t.Helper()
	testutil.SetupMiniRedis(t)
	db := testutil.SetupSQLite(t,
		&schema.UserRow{}, &schema.UserConfRow{}, &schema.ChatSessionRow{},
		&schema.ArticleMessageRow{}, &schema.GlobalNotifRow{}, &schema.UserGlobalNotifRow{},
	)
	testutil.SetConfig(&conf.Config{
		Jwt: conf.Jwt{Expire: 1, Secret: "router-test-secret", Issuer: "blogx-test"},
	})
	var env notifRouterEnv
	if withAdmin {
		env.admin = &schema.UserRow{Username: "router_admin", Password: "x", Role: enum.RoleAdmin}
		mustNoErr(t, "创建管理员", db.Create(env.admin).Error)
		env.adminToken = testutil.IssueAccessToken(t, env.admin)
	}
	env.user = &schema.UserRow{Username: "msg_user", Password: "x", Nickname: "msg", Role: enum.RoleUser}
	mustNoErr(t, "创建用户", db.Create(env.user).Error)
	env.userToken = testutil.IssueAccessToken(t, env.user)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api")
	runtimeMw := mw.NewRuntime(mw.RuntimeOptions{
		Verifier: testutil.AuthVerifier{Config: testutil.Config().Jwt},
		DB:       db, Redis: testutil.Redis(), JWT: testutil.Config().Jwt,
		Log: testutil.Config().Log, Logger: testutil.Logger(),
		System: testutil.Config().System, ClickHouseConfig: testutil.Config().ClickHouse,
	})
	h := notificationhttp.NewHandler(notificationapp.New(
		notificationmysql.NewMessage(db), notificationmysql.NewGlobal(db),
		notificationmysql.NewConf(db), notificationmysql.NewUsers(db),
		notificationmysql.NewChatUnread(db), nil, testutil.Logger(),
	))
	router.SitemsgRouter(api, runtimeMw, h)
	router.GlobalNotifRouter(api, runtimeMw, h)
	env.engine = r
	return env
}

func TestSitemsgRouterPutConfBindsJSON(t *testing.T) {
	env := setupNotifRouterEnv(t, false)
	env.doOK(t, http.MethodPut, "/api/sitemsg/conf", env.userToken, `{
		"digg_notice_enabled": false,
		"comment_notice_enabled": false,
		"favor_notice_enabled": false,
		"private_chat_notice_enabled": false
	}`, "更新消息配置")

	var confModel schema.UserConfRow
	mustNoErr(t, "查询用户消息配置", testutil.DB().Take(&confModel, env.user.ID).Error)
	if confModel.DiggNoticeEnabled || confModel.CommentNoticeEnabled ||
		confModel.FavorNoticeEnabled || confModel.PrivateChatNoticeEnabled {
		t.Fatalf("消息配置未按请求更新: %+v", confModel)
	}
}

func TestSitemsgRouterPostSupportsReadByID(t *testing.T) {
	env := setupNotifRouterEnv(t, false)
	db := testutil.DB()
	msg := schema.ArticleMessageRow{ReceiverID: env.user.ID, Type: message_enum.SystemType, Content: "system"}
	mustNoErr(t, "创建消息", db.Create(&msg).Error)

	env.doOK(t, http.MethodPost, "/api/sitemsg", env.userToken, fmt.Sprintf(`{"id":"%s"}`, msg.ID.String()), "按 id 标记已读")
	var check schema.ArticleMessageRow
	mustNoErr(t, "查询消息", db.Take(&check, msg.ID).Error)
	if !check.IsRead {
		t.Fatalf("消息未标记已读: %+v", check)
	}
}

func TestSitemsgRouterPostSupportsBatchReadByType(t *testing.T) {
	env := setupNotifRouterEnv(t, false)
	db := testutil.DB()
	msgs := []schema.ArticleMessageRow{
		{ReceiverID: env.user.ID, Type: message_enum.DiggArticleType, Content: "d1"},
		{ReceiverID: env.user.ID, Type: message_enum.FavorArticleType, Content: "f1"},
		{ReceiverID: env.user.ID, Type: message_enum.SystemType, Content: "s1"},
	}
	mustNoErr(t, "创建消息", db.Create(&msgs).Error)

	env.doOK(t, http.MethodPost, "/api/sitemsg", env.userToken, `{"t":2}`, "按类型批量已读")
	var checks []schema.ArticleMessageRow
	mustNoErr(t, "查询消息", db.Order("id asc").Find(&checks).Error)
	if !checks[0].IsRead || !checks[1].IsRead || checks[2].IsRead {
		t.Fatalf("批量已读范围异常: %+v", checks)
	}
}

func TestSitemsgRouterDeleteSupportsRemoveByID(t *testing.T) {
	env := setupNotifRouterEnv(t, false)
	db := testutil.DB()
	msg := schema.ArticleMessageRow{ReceiverID: env.user.ID, Type: message_enum.SystemType, Content: "system"}
	mustNoErr(t, "创建消息", db.Create(&msg).Error)

	env.doOK(t, http.MethodDelete, "/api/sitemsg", env.userToken, fmt.Sprintf(`{"id":"%s"}`, msg.ID.String()), "按 id 删除消息")
	var count int64
	mustNoErr(t, "查询消息", db.Model(&schema.ArticleMessageRow{}).Where("id = ?", msg.ID).Count(&count).Error)
	if count != 0 {
		t.Fatalf("消息未删除, count=%d", count)
	}
}

func TestSitemsgRouterDeleteSupportsBatchRemoveByType(t *testing.T) {
	env := setupNotifRouterEnv(t, false)
	db := testutil.DB()
	msgs := []schema.ArticleMessageRow{
		{ReceiverID: env.user.ID, Type: message_enum.DiggArticleType, Content: "d1"},
		{ReceiverID: env.user.ID, Type: message_enum.FavorArticleType, Content: "f1"},
		{ReceiverID: env.user.ID, Type: message_enum.SystemType, Content: "s1"},
	}
	mustNoErr(t, "创建消息", db.Create(&msgs).Error)

	env.doOK(t, http.MethodDelete, "/api/sitemsg", env.userToken, `{"t":2}`, "按类型批量删除消息")
	var remain []schema.ArticleMessageRow
	mustNoErr(t, "查询消息", db.Order("id asc").Find(&remain).Error)
	if len(remain) != 1 || remain[0].Type != message_enum.SystemType {
		t.Fatalf("批量删除范围异常: %+v", remain)
	}
}

func TestSitemsgRouterGetUserSummary(t *testing.T) {
	env := setupNotifRouterEnv(t, false)
	db := testutil.DB()

	registerAt := time.Now().Add(-24 * time.Hour).Round(time.Second)
	mustNoErr(t, "更新用户注册时间", db.Model(env.user).Update("created_at", registerAt).Error)
	mustNoErr(t, "创建站内消息", db.Create(&[]schema.ArticleMessageRow{
		{ReceiverID: env.user.ID, Type: message_enum.CommentArticleType, Content: "comment-unread"},
		{ReceiverID: env.user.ID, Type: message_enum.DiggArticleType, Content: "digg-unread"},
		{ReceiverID: env.user.ID, Type: message_enum.SystemType, Content: "system-unread"},
		{ReceiverID: env.user.ID, Type: message_enum.SystemType, Content: "system-read", IsRead: true},
	}).Error)

	exp := time.Now().Add(24 * time.Hour)
	notifs := []schema.GlobalNotifRow{
		{Title: "global-unread", Content: "global-unread", UserVisibleRule: global_notif_enum.UserVisibleAllUsers, ExpireTime: exp},
		{Title: "global-read", Content: "global-read", UserVisibleRule: global_notif_enum.UserVisibleAllUsers, ExpireTime: exp},
	}
	mustNoErr(t, "创建全局通知", db.Create(&notifs).Error)

	peer := &schema.UserRow{Username: "msg_peer", Password: "x", Nickname: "peer", Role: enum.RoleUser}
	mustNoErr(t, "创建会话对方", db.Create(peer).Error)
	mustNoErr(t, "创建私信会话", db.Create(&schema.ChatSessionRow{SessionID: "chat:100:200", UserID: env.user.ID, ReceiverID: env.user.ID, UnreadCount: 2}).Error)
	softDeleted := &schema.ChatSessionRow{SessionID: "chat:100:300", UserID: env.user.ID, ReceiverID: peer.ID, UnreadCount: 3}
	mustNoErr(t, "创建待软删私信会话", db.Create(softDeleted).Error)
	mustNoErr(t, "软删私信会话", db.Delete(softDeleted).Error)

	now := time.Now()
	mustNoErr(t, "创建全局通知用户态", db.Create(&schema.UserGlobalNotifRow{MsgID: notifs[1].ID, UserID: env.user.ID, IsRead: true, ReadAt: &now}).Error)

	w := env.doOK(t, http.MethodGet, "/api/sitemsg/user", env.userToken, "", "查询用户消息统计")
	var body struct {
		Data map[string]int `json:"data"`
	}
	mustNoErr(t, "解析响应", json.Unmarshal(w.Body.Bytes(), &body))
	want := map[string]int{
		"comment_msg_count": 1, "digg_favor_msg_count": 1,
		"system_msg_count": 1, "global_msg_count": 1, "private_msg_count": 2,
	}
	for k, v := range want {
		if body.Data[k] != v {
			t.Fatalf("%s 异常: got=%d want=%d body=%s", k, body.Data[k], v, w.Body.String())
		}
	}
}
