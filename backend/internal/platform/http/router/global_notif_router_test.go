package router_test

import (
	"fmt"
	"myblogx/internal/kernel/enum/global_notif_enum"
	"myblogx/internal/testkit/schema"
	"myblogx/test/testutil"
	"net/http"
	"testing"
	"time"
)

func TestGlobalNotifRouterAdminCreateAndUserList(t *testing.T) {
	env := setupNotifRouterEnv(t, true)
	env.doOK(t, http.MethodPost, "/api/global_notif", env.adminToken,
		`{"title":"router-notif","content":"hello router","user_visible_rule":3}`, "管理员创建通知")
	env.doOK(t, http.MethodGet, "/api/global_notif?type=1", env.userToken, "", "用户查询通知")
}

func TestGlobalNotifRouterDeletePaths(t *testing.T) {
	env := setupNotifRouterEnv(t, true)
	db := testutil.DB()

	registerAt := time.Now().Add(-2 * time.Hour).Round(time.Second)
	mustNoErr(t, "更新用户注册时间", db.Model(env.user).Update("created_at", registerAt).Error)

	exp := time.Now().Add(2 * time.Hour)
	seed := []schema.GlobalNotifRow{
		{Title: "user-visible", Content: "user-visible", ActionUser: env.admin.ID, UserVisibleRule: global_notif_enum.UserVisibleAllUsers, ExpireTime: exp},
		{Title: "admin-delete", Content: "admin-delete", ActionUser: env.admin.ID, UserVisibleRule: global_notif_enum.UserVisibleAllUsers, ExpireTime: exp},
	}
	mustNoErr(t, "创建通知", db.Create(&seed).Error)

	var list []schema.GlobalNotifRow
	mustNoErr(t, "查询通知", db.Order("id asc").Find(&list).Error)
	userNotif, adminNotif := list[0], list[1]

	env.doOK(t, http.MethodDelete, "/api/global_notif/user", env.userToken, fmt.Sprintf(`{"id_list":[%s]}`, userNotif.ID), "用户删除通知")
	var userState schema.UserGlobalNotifRow
	mustNoErr(t, "查询用户删除状态", db.Unscoped().Take(&userState, "user_id = ? and msg_id = ?", env.user.ID, userNotif.ID).Error)
	if !userState.DeletedAt.Valid {
		t.Fatalf("用户删除通知后应存在软删除标记: %+v", userState)
	}

	env.doOK(t, http.MethodDelete, "/api/global_notif", env.adminToken, fmt.Sprintf(`{"id_list":[%s]}`, adminNotif.ID), "管理员删除通知")
	var count int64
	mustNoErr(t, "查询管理员删除结果", db.Model(&schema.GlobalNotifRow{}).Where("id = ?", adminNotif.ID).Count(&count).Error)
	if count != 0 {
		t.Fatalf("管理员删除通知未生效, count=%d", count)
	}
}

func TestGlobalNotifRouterReadPath(t *testing.T) {
	env := setupNotifRouterEnv(t, true)
	db := testutil.DB()

	notif := schema.GlobalNotifRow{
		Title: "router-read", Content: "router-read", ActionUser: env.admin.ID,
		UserVisibleRule: global_notif_enum.UserVisibleAllUsers, ExpireTime: time.Now().Add(2 * time.Hour),
	}
	mustNoErr(t, "创建通知", db.Create(&notif).Error)

	env.doOK(t, http.MethodPost, "/api/global_notif/read", env.userToken, fmt.Sprintf(`{"id_list":[%s]}`, notif.ID), "读取通知")

	var state schema.UserGlobalNotifRow
	mustNoErr(t, "查询读取状态", db.Take(&state, "user_id = ? and msg_id = ?", env.user.ID, notif.ID).Error)
	if !state.IsRead || state.ReadAt == nil {
		t.Fatalf("读取状态未正确写入: %+v", state)
	}
}
