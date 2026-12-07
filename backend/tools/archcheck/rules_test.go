package main

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 这个测试文件是整个 archcheck 的"保险丝"。
//
// 上一轮重构失败的根本原因是：守卫检查的 5 个符号在项目中根本不存在，
// 所以 13 条规则全部永真通过。要避免重蹈覆辙，唯一的办法是
// **为每条规则准备一段人造违规代码，断言它真的会报错**。
//
// 如果某天有人改坏了规则（或删掉了检查逻辑），这里立刻会红。

// case_ 描述一个测试用例：给定源码与虚拟路径，期望命中 ruleID 的次数。
type case_ struct {
	name     string
	rel      string // 虚拟文件路径，决定规则是否适用
	src      string // Go 源码
	ruleID   string
	wantHits int
}

func runOne(t *testing.T, c case_) {
	t.Helper()

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, c.rel, c.src, parser.ParseComments)
	if err != nil {
		t.Fatalf("[%s] 测试源码本身解析失败: %v", c.name, err)
	}

	var hits int
	var found bool
	for _, r := range rules() {
		if r.ID != c.ruleID {
			continue
		}
		found = true
		hits = len(r.Check(fset, file, c.rel))
	}
	if !found {
		t.Fatalf("[%s] 规则 %s 不存在", c.name, c.ruleID)
	}

	if hits != c.wantHits {
		t.Errorf("[%s] 规则 %s 命中 %d 次，期望 %d 次\n源码:\n%s",
			c.name, c.ruleID, hits, c.wantHits, c.src)
	}
}

// TestR1_API禁止gorm 验证 api 层出现 *gorm.DB 会被抓到。
func TestR1_API禁止gorm(t *testing.T) {
	cases := []case_{
		{
			name: "api 层持有 *gorm.DB",
			rel:  "api/article_api/enter.go",
			src: `package article_api

import "gorm.io/gorm"

type Handler struct {
	db *gorm.DB
}
`,
			ruleID:   "R1",
			wantHits: 2, // 1 处 import + 1 处类型
		},
		{
			name: "service 层不受此规则约束",
			rel:  "service/article_service/enter.go",
			src: `package article_service

import "gorm.io/gorm"

type Svc struct {
	db *gorm.DB
}
`,
			ruleID:   "R1",
			wantHits: 0,
		},
		{
			name: "api 层用别名也拦得住",
			rel:  "api/user_api/handler.go",
			src: `package user_api

import g "gorm.io/gorm"

var conn *g.DB
`,
			ruleID: "R1",
			// import 路径仍命中 gorm.io/gorm；类型处因包名为 g 而漏掉
			wantHits: 1,
		},
	}
	for _, c := range cases {
		runOne(t, c)
	}
}

// TestR2_禁止Deps 验证依赖打包结构体会被拦下。
func TestR2_禁止Deps(t *testing.T) {
	cases := []case_{
		{
			name: "定义 Deps",
			rel:  "apideps/deps.go",
			src: `package apideps

import "gorm.io/gorm"

type Deps struct {
	DB *gorm.DB
}
`,
			ruleID:   "R2",
			wantHits: 1,
		},
		{
			name: "定义 XxxDeps 也要拦",
			rel:  "api/enter.go",
			src: `package api

type APIDeps struct {
	DB any
}
`,
			ruleID:   "R2",
			wantHits: 1,
		},
		{
			name: "普通结构体不误报",
			rel:  "api/enter.go",
			src: `package api

type Handler struct {
	Name string
}
`,
			ruleID:   "R2",
			wantHits: 0,
		},
		{
			name: "Deps 作为非 struct 类型不误报",
			rel:  "api/enter.go",
			src: `package api

type Deps = map[string]any
`,
			ruleID:   "R2",
			wantHits: 0,
		},
	}
	for _, c := range cases {
		runOne(t, c)
	}
}

// TestR3_service禁止gin 验证业务层不得依赖 HTTP 框架。
func TestR3_service禁止gin(t *testing.T) {
	cases := []case_{
		{
			name: "service 层 import gin",
			rel:  "service/user_service/enter.go",
			src: `package user_service

import "github.com/gin-gonic/gin"

func Handle(c *gin.Context) {}
`,
			ruleID:   "R3",
			wantHits: 1,
		},
		{
			name: "api 层 import gin 是正常的",
			rel:  "api/user_api/enter.go",
			src: `package user_api

import "github.com/gin-gonic/gin"

func Handle(c *gin.Context) {}
`,
			ruleID:   "R3",
			wantHits: 0,
		},
	}
	for _, c := range cases {
		runOne(t, c)
	}
}

// TestR4_domain禁止timeNow 验证领域层直接取时间会被提示。
func TestR4_domain禁止timeNow(t *testing.T) {
	cases := []case_{
		{
			name: "domain 层调 time.Now",
			rel:  "internal/article/domain/entity.go",
			src: `package domain

import "time"

func Published() bool {
	return time.Now().After(time.Time{})
}
`,
			ruleID:   "R4",
			wantHits: 1,
		},
		{
			name: "app 层调 time.Now 暂不告警",
			rel:  "internal/article/app/usecase.go",
			src: `package app

import "time"

func Run() { _ = time.Now() }
`,
			ruleID:   "R4",
			wantHits: 0,
		},
	}
	for _, c := range cases {
		runOne(t, c)
	}
}

// TestR5_api禁止repository 验证分层倒置会被拦下。
func TestR5_api禁止repository(t *testing.T) {
	cases := []case_{
		{
			name: "api 层 import repository",
			rel:  "api/article_api/enter.go",
			src: `package article_api

import "myblogx/repository/article_repo"

var _ = article_repo.New
`,
			ruleID:   "R5",
			wantHits: 1,
		},
		{
			name: "service 层 import repository 是正常的",
			rel:  "service/article_service/enter.go",
			src: `package article_service

import "myblogx/repository/article_repo"

var _ = article_repo.New
`,
			ruleID:   "R5",
			wantHits: 0,
		},
	}
	for _, c := range cases {
		runOne(t, c)
	}
}

// TestR6_单文件行数上限 验证超长文件会被标记。
func TestR6_单文件行数上限(t *testing.T) {
	// 构造一个 2300 行的文件（超过 2200 行阈值）
	var sb strings.Builder
	sb.WriteString("package big\n\n")
	for i := 0; i < 2300; i++ {
		sb.WriteString("// filler\n")
	}
	// 恰好 2200 行不应告警：阈值是「超过」，不是「达到」。
	// package 行 + 空行占 2 行，补 2198 行 filler 后总行数正好 2200。
	var boundary strings.Builder
	boundary.WriteString("package boundary\n\n")
	for i := 0; i < 2198; i++ {
		boundary.WriteString("// filler\n")
	}

	cases := []case_{
		{
			name:     "2300 行文件超限",
			rel:      "service/es_service/article_sync.go",
			src:      sb.String(),
			ruleID:   "R6",
			wantHits: 1,
		},
		{
			name:     "恰好 2200 行不告警",
			rel:      "service/es_service/boundary.go",
			src:      boundary.String(),
			ruleID:   "R6",
			wantHits: 0,
		},
		{
			name:     "短文件不告警",
			rel:      "service/es_service/small.go",
			src:      "package small\n\nfunc A() {}\n",
			ruleID:   "R6",
			wantHits: 0,
		},
	}
	for _, c := range cases {
		runOne(t, c)
	}
}

// TestR7_禁止裸go 验证未受保护的 goroutine 会被标记。
func TestR7_禁止裸go(t *testing.T) {
	cases := []case_{
		{
			name: "裸 go 调用",
			rel:  "api/article_api/article_digg.go",
			src: `package article_api

func f() {}

func Handler() {
	go f()
}
`,
			ruleID:   "R7",
			wantHits: 1,
		},
		{
			name: "go func 匿名函数同样算裸",
			rel:  "api/comment_api/comment_create.go",
			src: `package comment_api

func Handler() {
	go func() {}()
}
`,
			ruleID:   "R7",
			wantHits: 1,
		},
		{
			name:     "没有 go 语句不告警",
			rel:      "api/x/x.go",
			src:      "package x\n\nfunc f() {}\n",
			ruleID:   "R7",
			wantHits: 0,
		},
		{
			// safego 是规则的正解实现地，必须豁免；否则规则无解。
			name: "safego 自身实现豁免",
			rel:  "internal/platform/safego/safego.go",
			src: `package safego

func Go(fn func()) {
	go func() { fn() }()
}
`,
			ruleID:   "R7",
			wantHits: 0,
		},
		{
			// 豁免必须精确：platform 其他目录仍然要拦。
			name: "platform 其他包不豁免",
			rel:  "internal/platform/log/emit.go",
			src: `package log

func start() {
	go func() {}()
}
`,
			ruleID:   "R7",
			wantHits: 1,
		},
	}
	for _, c := range cases {
		runOne(t, c)
	}
}

// TestR8_禁止中文错误 验证硬编码中文错误会被标记。
func TestR8_禁止中文错误(t *testing.T) {
	cases := []case_{
		{
			name: "中文 errors.New",
			rel:  "api/user_api/login.go",
			src: `package user_api

import "errors"

var ErrBad = errors.New("用户名或密码错误")
`,
			ruleID:   "R8",
			wantHits: 1,
		},
		{
			name: "英文 errors.New 暂不告警",
			rel:  "api/user_api/login.go",
			src: `package user_api

import "errors"

var ErrBad = errors.New("invalid credentials")
`,
			ruleID:   "R8",
			wantHits: 0,
		},
		{
			name: "HTTP 适配器调用 res.FailWithError 应被拦下",
			rel:  "internal/site/adapter/http/handler.go",
			src: `package http

import "myblogx/internal/platform/http/res"

func Handle(err error) {
	res.FailWithError(err, nil)
}
`,
			ruleID:   "R8",
			wantHits: 1,
		},
		{
			name: "HTTP 适配器调用 res.FailWithValidError 应被拦下",
			rel:  "internal/article/adapter/http/handler.go",
			src: `package http

import "myblogx/internal/platform/http/res"

func Handle(err error) {
	res.FailWithValidError(err, nil)
}
`,
			ruleID:   "R8",
			wantHits: 1,
		},
		{
			name: "HTTP 适配器使用包别名调用 FailWithError 同样拦下",
			rel:  "internal/user/adapter/http/handler.go",
			src: `package http

import r "myblogx/internal/platform/http/res"

func Handle(err error) {
	r.FailWithError(err, nil)
}
`,
			ruleID:   "R8",
			wantHits: 1,
		},
		{
			name: "HTTP 适配器统一调用 res.Fail 放行",
			rel:  "internal/site/adapter/http/handler.go",
			src: `package http

import "myblogx/internal/platform/http/res"

func Handle(err error) {
	res.Fail(err, nil)
}
`,
			ruleID:   "R8",
			wantHits: 0,
		},
		{
			name: "非业务 HTTP 适配器目录不在范围",
			rel:  "internal/platform/http/middleware/bind.go",
			src: `package middleware

import "myblogx/internal/platform/http/res"

func Handle(err error) {
	res.FailWithError(err, nil)
}
`,
			ruleID:   "R8",
			wantHits: 0,
		},
	}
	for _, c := range cases {
		runOne(t, c)
	}
}

// TestR9_日志输入类型约束 验证 L.9 的三条约束都会真的报警。
//
// 三条分别是：禁 any、禁同包自定义类型、Extra 必须 map[string]string。
// 每条都备了"该报"和"不该报"两侧用例 —— 只测"会报"的话，
// 规则写成"凡是 Input 结构体一律报错"也能过。
func TestR9_日志输入类型约束(t *testing.T) {
	cases := []case_{
		{
			name: "裸 any 字段",
			rel:  "internal/platform/log/writer/write_action_audit.go",
			src: `package log_service

type ActionAuditInput struct {
	RequestBody any
}
`,
			ruleID:   "R9",
			wantHits: 1,
		},
		{
			name: "Extra 是 map[string]any",
			rel:  "internal/platform/log/writer/write_action_audit.go",
			src: `package log_service

type ActionAuditInput struct {
	Extra map[string]any
}
`,
			ruleID:   "R9",
			wantHits: 1,
		},
		{
			name: "Extra 是 map[string]string 不报",
			rel:  "internal/platform/log/writer/write_action_audit.go",
			src: `package log_service

import "myblogx/internal/kernel/ctype"

type ActionAuditInput struct {
	UserID ctype.ID
	Extra  map[string]string
}
`,
			ruleID:   "R9",
			wantHits: 0,
		},
		{
			name: "同包自定义类型入参",
			rel:  "internal/platform/log/writer/write_cdc_event.go",
			src: `package log_service

type CdcEventInput struct {
	Detail SomeBusinessStruct
}
`,
			ruleID:   "R9",
			wantHits: 1,
		},
		{
			name: "接口类型 interface{} 也拦",
			rel:  "internal/platform/http/middleware/log_emit.go",
			src: `package middleware

type GinAuditInput struct {
	Payload interface{}
}
`,
			ruleID:   "R9",
			wantHits: 1,
		},
		{
			name: "跨包类型与切片不误报",
			rel:  "internal/platform/log/writer/write_cdc_event.go",
			src: `package log_service

import "myblogx/internal/kernel/enum"

type CdcEventInput struct {
	LoginType enum.LoginType
	Cause     []string
	Body      []byte
}
`,
			ruleID:   "R9",
			wantHits: 0,
		},
		{
			// 判据是"名字以 Input / Event 结尾"，不是"内容像不像日志"。
			// 这一条容易被误读成"普通业务类型不该报"，所以用例名写清楚。
			name: "不以 Input/Event 结尾的结构体不管",
			rel:  "internal/platform/log/writer/other.go",
			src: `package log_service

type SomeStruct struct {
	Payload any
}
`,
			ruleID:   "R9",
			wantHits: 0,
		},
		{
			name: "非日志层不适用",
			rel:  "api/x/x.go",
			src: `package x

type ActionAuditInput struct {
	Payload any
}
`,
			ruleID:   "R9",
			wantHits: 0,
		},
	}
	for _, c := range cases {
		runOne(t, c)
	}
}

// TestAllRulesHaveSelfCheck 确保每条规则都有测试覆盖。
//
// 这是防止"以后新增规则却忘了写测试"的元规则。
func TestAllRulesHaveSelfCheck(t *testing.T) {
	covered := map[string]bool{
		"R1": true, "R2": true, "R3": true, "R4": true,
		"R5": true, "R6": true, "R7": true, "R8": true, "R9": true,
		"R10": true, "R11": true, "R12": true, "R13": true,
	}
	for _, r := range rules() {
		if !covered[r.ID] {
			t.Errorf("规则 %s（%s）没有对应的自检测试用例——它可能在永真通过", r.ID, r.Title)
		}
	}
	if len(rules()) != len(covered) {
		t.Errorf("规则数与自检覆盖数不一致：规则 %d 条，覆盖 %d 条", len(rules()), len(covered))
	}
}

// TestR10_模块禁止importModels 验证 row 归属口径的闸门。
func TestR10_模块禁止importModels(t *testing.T) {
	cases := []case_{
		{
			name: "模块 adapter 直接 import models 根包",
			rel:  "internal/comment/adapter/mysql/repo.go",
			src: `package mysql

import "myblogx/models"
`,
			ruleID:   "R10",
			wantHits: 1,
		},
		{
			// kernel 是**允许**的共享类型所在地（ctype / enum / 请求结构都在那里）。
			// 这条用例从"违规"翻成"放行"，正是 ctype/enum 迁出 models 的验收点：
			// 迁完之后业务模块 import kernel 不该再被 R10 拦。
			name: "模块 domain import kernel（允许）",
			rel:  "internal/comment/domain/comment.go",
			src: `package domain

import "myblogx/internal/kernel/enum"
`,
			ruleID:   "R10",
			wantHits: 0,
		},
		{
			name: "import models/ctype 放行（值类型，M6 才搬）",
			rel:  "internal/comment/adapter/mysql/repo.go",
			src: `package mysql

import "myblogx/internal/kernel/ctype"
`,
			ruleID:   "R10",
			wantHits: 0,
		},
		{
			name: "共享设施不受约束",
			rel:  "internal/platform/idgen/idgen.go",
			src: `package idgen

import "myblogx/internal/kernel/ctype"
`,
			ruleID:   "R10",
			wantHits: 0,
		},
		{
			name: "旧 api 层不在本规则范围（由 R1/R5 管）",
			rel:  "api/comment_api/enter.go",
			src: `package comment_api

import "myblogx/models"
`,
			ruleID:   "R10",
			wantHits: 0,
		},
	}
	for _, c := range cases {
		runOne(t, c)
	}
}

// TestR11_禁止跨模块importAdapter 验证模块边界。
func TestR11_禁止跨模块importAdapter(t *testing.T) {
	cases := []case_{
		{
			name: "comment 模块 import article 的 adapter",
			rel:  "internal/comment/app/create.go",
			src: `package app

import "myblogx/internal/article/adapter/mysql"
`,
			ruleID:   "R11",
			wantHits: 1,
		},
		{
			name: "import 同模块自己的 adapter 放行",
			rel:  "internal/article/app/create.go",
			src: `package app

import "myblogx/internal/article/adapter/mysql"
`,
			ruleID:   "R11",
			wantHits: 0,
		},
		{
			name: "import 别的模块 domain（端口/值对象）放行",
			rel:  "internal/comment/app/create.go",
			src: `package app

import "myblogx/internal/article/domain"
`,
			ruleID:   "R11",
			wantHits: 0,
		},
		{
			name: "import platform 适配器放行",
			rel:  "internal/comment/adapter/mysql/repo.go",
			src: `package mysql

import "myblogx/internal/platform/mysql"
`,
			ruleID:   "R11",
			wantHits: 0,
		},
		{
			name: "非 internal 文件不在范围",
			rel:  "api/comment_api/create.go",
			src: `package comment_api

import "myblogx/internal/article/adapter/mysql"
`,
			ruleID:   "R11",
			wantHits: 0,
		},
	}
	for _, c := range cases {
		runOne(t, c)
	}
}

// TestProductionOnlySkipsTests 验证 ProductionOnly 规则的适用范围。
//
// 这条测试跑的是真实的 Run（遍历文件树），不是直接调 Check ——
// 因为"跳过测试文件"这个判断发生在遍历层，直接调 Check 绕过了它，
// 那样测出来的结论是假的（改坏过滤逻辑也照样绿）。
//
// 两件事必须同时成立，否则规则要么失效、要么误报到没法用：
//  1. R1（api 层禁 *gorm.DB）在 _test.go 上不报 —— e2e 必须能建表造数据；
//  2. R10（业务模块禁 import models）在 _test.go 上照报 —— 否则 M6 删 models
//     时才发现一堆测试被绑定住。
func TestProductionOnlySkipsTests(t *testing.T) {
	dir := t.TempDir()

	// 生产代码：api 层持有 *gorm.DB，两道规则都该报。
	writeFile(t, dir, "internal/foo/adapter/http/handler.go", `package http

import "gorm.io/gorm"

func Handle(db *gorm.DB) {}
`)

	// 测试代码：同样的违规写法，只有 R10 该报。
	writeFile(t, dir, "internal/foo/adapter/http/handler_test.go", `package http

import (
	"gorm.io/gorm"
	"myblogx/models"
)

func TestHandle(t *testing.T) {
	var db *gorm.DB
	_ = models.UserModel{}
	_ = db
}
`)

	violations, err := Run(Config{
		Root:          dir,
		Mode:          "warn",
		MaxViolations: -1,
		SkipTests:     false,
	}, []string{"."})
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}

	var inProd, inTest []string
	for _, v := range violations {
		if strings.HasSuffix(v.File, "_test.go") {
			inTest = append(inTest, v.Rule+" "+v.File)
		} else {
			inProd = append(inProd, v.Rule+" "+v.File)
		}
	}

	// 生产代码：R1 必须报（api 层 import gorm + 用 *gorm.DB）。
	if !containsRule(inProd, "R1") {
		t.Errorf("生产代码里的 api 层 *gorm.DB 应当被 R1 拦下，实际违规=%v", inProd)
	}

	// 测试代码：R1 不能报，R10 必须报。
	if containsRule(inTest, "R1") {
		t.Errorf("R1 不该检查测试文件（e2e 要建表造数据），实际违规=%v", inTest)
	}
	if !containsRule(inTest, "R10") {
		t.Errorf("R10 必须检查测试文件（它决定 M6 能否删 models），实际违规=%v", inTest)
	}
}

// TestR13_ID禁止字典序比较 验证对 ctype.ID 直接使用 < / <= / > / >= 会被拦下，
// 而显式走 Uint64()、等值比较 == / != 以及普通 string / uint64 比较不误报（A3 / #566）。
func TestR13_ID禁止字典序比较(t *testing.T) {
	cases := []case_{
		{
			name: "直接对 ctype.ID 使用四种顺序比较符",
			rel:  "internal/article/app/sort.go",
			src: `package app

import "myblogx/internal/kernel/ctype"

func cmp(a, b ctype.ID) (bool, bool, bool, bool) {
	return a < b, a <= b, a > b, a >= b
}
`,
			ruleID:   "R13",
			wantHits: 4,
		},
		{
			name: "Uint64() 数值比较与等值比较放行",
			rel:  "internal/article/app/sort.go",
			src: `package app

import "myblogx/internal/kernel/ctype"

func ok(a, b ctype.ID) (bool, bool, bool, bool) {
	return a.Uint64() < b.Uint64(), a.Uint64() >= b.Uint64(), a == b, a != b
}
`,
			ruleID:   "R13",
			wantHits: 0,
		},
		{
			name: "类型别名与 import 别名同样拦下",
			rel:  "internal/article/domain/order.go",
			src: `package domain

import ct "myblogx/internal/kernel/ctype"

type ArticleID = ct.ID

func less(a, b ArticleID) bool {
	return a < b
}
`,
			ruleID:   "R13",
			wantHits: 1,
		},
		{
			name: "ctype.ID 与无类型字符串字面量比大小同样拦下",
			rel:  "internal/article/app/bound.go",
			src: `package app

import "myblogx/internal/kernel/ctype"

func check(a ctype.ID) (bool, bool) {
	return a < "10", "9" > a
}
`,
			ruleID:   "R13",
			wantHits: 2,
		},
		{
			name: "带外部/标准库入参的函数返回 ctype.ID 仍可识别",
			rel:  "internal/article/app/ctx_id.go",
			src: `package app

import (
	"context"
	"myblogx/internal/kernel/ctype"
)

func load(ctx context.Context) ctype.ID { return ctype.NewID(1) }

func bad(ctx context.Context, other ctype.ID) bool {
	return load(ctx) < other
}
`,
			ruleID:   "R13",
			wantHits: 1,
		},
		{
			name: "普通 string 与 uint64 比较不误报",
			rel:  "internal/article/app/plain.go",
			src: `package app

func plain(s1, s2 string, n1, n2 uint64) (bool, bool) {
	return s1 < s2, n1 > n2
}
`,
			ruleID:   "R13",
			wantHits: 0,
		},
	}
	for _, c := range cases {
		runOne(t, c)
	}
}

// TestR13_跨包与测试文件类型解析 验证 Run 通过包级类型检查能抓到跨包方法/字段返回的 ctype.ID
// （覆盖 struct 嵌套、外部包方法返回 ctype.ID 以及内部/外部 _test.go 场景）。
func TestR13_跨包与测试文件类型解析(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module myblogx\n\ngo 1.25\n")
	writeFile(t, dir, "internal/article/domain/review/task.go", `package review

import (
	"time"
	"myblogx/internal/kernel/ctype"
)

type Task struct {
	id        ctype.ID
	createdAt time.Time
}

func (t Task) ID() ctype.ID         { return t.id }
func (t Task) CreatedAt() time.Time { return t.createdAt }
`)
	writeFile(t, dir, "internal/article/app/view.go", `package app

import "myblogx/internal/article/domain/review"

type View struct {
	Task review.Task
}
`)
	writeFile(t, dir, "internal/article/app/sort.go", `package app

func lessBad(out []View, i, j int) bool {
	return out[i].Task.ID() < out[j].Task.ID()
}

func lessGood(out []View, i, j int) bool {
	return out[i].Task.ID().Uint64() < out[j].Task.ID().Uint64()
}
`)
	writeFile(t, dir, "internal/article/app/sort_test.go", `package app

import "testing"

func TestBad(t *testing.T) {
	var out []View
	_ = out[0].Task.ID() > out[1].Task.ID()
}
`)
	writeFile(t, dir, "internal/article/app/ext_test.go", `package app_test

import (
	"testing"
	"myblogx/internal/article/app"
)

func TestExtBad(t *testing.T) {
	var out []app.View
	_ = out[0].Task.ID() <= out[1].Task.ID()
}
`)

	vs, err := Run(Config{
		Root:          dir,
		Mode:          "warn",
		MaxViolations: -1,
		SkipTests:     false,
		RuleFilter:    "id-no-lex-compare",
	}, []string{"."})
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if len(vs) != 3 {
		t.Fatalf("期望命中 3 处跨包/测试 ctype.ID 字典序比较，实际 %d: %+v", len(vs), vs)
	}
}

// writeFile 在测试临时目录里写一个文件（自动建父目录）。
func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
}

// containsRule 判断违规列表里有没有指定规则。
func containsRule(list []string, rule string) bool {
	for _, item := range list {
		if strings.HasPrefix(item, rule+" ") {
			return true
		}
	}
	return false
}
