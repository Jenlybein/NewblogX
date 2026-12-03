# blogx

[![Go](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)](backend/)
[![Nuxt](https://img.shields.io/badge/Nuxt-4.4-00DC82?logo=nuxt&logoColor=white)](frontend/)
[![Vue](https://img.shields.io/badge/Vue-3.5-4FC08D?logo=vuedotjs&logoColor=white)](frontend_admin/)
[![OpenAPI](https://img.shields.io/badge/OpenAPI-3.1-6BA539?logo=openapiinitiative&logoColor=white)](docs/architecture/contracts.md)
[![AI Agent](https://img.shields.io/badge/AI%20Agent-eino-6E56CF)](docs/architecture/ai-agent-design.md)
[![Runtime Skills](https://img.shields.io/badge/Skills-Agent%20Skills-F59E0B)](skills/)
[![Docker](https://img.shields.io/badge/Docker-Compose%20v2-2496ED?logo=docker&logoColor=white)](deploy/)

一个可以自己部署的个人博客与内容社区系统。

它包含三块核心程序：一个 **Go 后端接口**、一个 **Nuxt 读者站**（看文章、搜索、评论、私信、右下角 AI 助手「捏捏」），以及一个 **Nuxt 管理后台**（发文审核、站点开关、AI 模型配置、内容过滤、数据看板）；底层配齐了 MySQL、Redis、Elasticsearch 和 ClickHouse。

---

## 一、快速上手（Docker 一键编排）

不管你是本地跑还是上服务器，**前两步完全一样**：装好 Docker → 下载代码并生成随机密码。

### 第 1 步：准备环境与生成密码

确保机器已安装 **Docker 24+** 和 **Docker Compose v2**（执行 `docker compose version` 能看到 `v2.x` 即可；Ubuntu 22.04+ 服务器推荐至少 4 GB 内存）。

```bash
# 1. 下载代码并进入编排目录
git clone https://github.com/Jenlybein/NewblogX.git blogx
cd blogx/deploy/compose/production

# 2. 复制配置模板，并自动生成一套随机密码写入 .env
cp env.example .env
rand() { openssl rand -base64 24 | tr -d '/+=' ; }
DBPASS="$(rand)"
sed -i \
  -e "s|^BLOGX_JWT_SECRET=.*|BLOGX_JWT_SECRET='$(openssl rand -base64 36 | tr -d '/+=')'|" \
  -e "s|^BLOGX_JWT_ISSUER=.*|BLOGX_JWT_ISSUER='blogx'|" \
  -e "s|^BLOGX_DB_PASSWORD=.*|BLOGX_DB_PASSWORD='$DBPASS'|" \
  -e "s|^BLOGX_DB_REPL_PASSWORD=.*|BLOGX_DB_REPL_PASSWORD='$(rand)'|" \
  -e "s|^BLOGX_RIVER_MYSQL_PASSWORD=.*|BLOGX_RIVER_MYSQL_PASSWORD='$DBPASS'|" \
  -e "s|^BLOGX_IMAGE_REF_RIVER_MYSQL_PASSWORD=.*|BLOGX_IMAGE_REF_RIVER_MYSQL_PASSWORD='$DBPASS'|" \
  -e "s|^BLOGX_REDIS_USERNAME=.*|BLOGX_REDIS_USERNAME=''|" \
  -e "s|^BLOGX_REDIS_PASSWORD=.*|BLOGX_REDIS_PASSWORD='$(rand)'|" \
  -e "s|^BLOGX_ES_PASSWORD=.*|BLOGX_ES_PASSWORD='$(rand)'|" \
  -e "s|^BLOGX_CLICKHOUSE_PASSWORD=.*|BLOGX_CLICKHOUSE_PASSWORD='$(rand)'|" \
  .env
```

> **新手最容易踩的两个坑（上面脚本已自动处理，手改 `.env` 时千万别改坏）**：
> 1. `BLOGX_REDIS_USERNAME` **必须留空**，因为自带的 Redis 只开了密码认证，没有用户名。
> 2. 两个 `*_RIVER_MYSQL_PASSWORD` **必须和 `BLOGX_DB_PASSWORD` 一模一样**，否则不报错但站内搜索永远搜不到新文章。

---

### 第 2 步：按你的场景选一条路线启动

#### 路线 A：在自己电脑上跑起来（最省事）

不用改 `.env` 里的任何地址，模板默认就是本机开发模式：

```bash
# Linux 宿主机需执行一次（Windows/macOS 的 Docker Desktop 可跳过）
sudo sysctl -w vm.max_map_count=262144

docker compose up -d --build
docker compose ps   # 等所有容器状态变成 healthy
```

**怎么验证成功？** 浏览器打开：
- 读者站：`http://localhost`
- 管理后台：`http://localhost/admin/`（**注意末尾斜杠**）

---

#### 路线 B：部署到云服务器（正式 HTTPS 上线）

**动手前确认两件事**：域名已经解析到服务器公网 IP，且云厂商安全组同时放行了 **80 和 443** 两个端口（只放 80 会导致 HTTPS 一直转圈超时）。

1. **把 `.env` 里的地址改成你的域名**：
   ```bash
   DOMAIN=换成你的域名
   sed -i \
     -e "s|^BLOGX_NGINX_ENV=.*|BLOGX_NGINX_ENV='production'|" \
     -e "s|^BLOGX_APP_ENV=.*|BLOGX_APP_ENV='production'|" \
     -e "s|^BLOGX_WEB_ENV_PROFILE=.*|BLOGX_WEB_ENV_PROFILE='production'|" \
     -e "s|^BLOGX_ADMIN_ENV_PROFILE=.*|BLOGX_ADMIN_ENV_PROFILE='production'|" \
     -e "s|^BLOGX_WEB_SITE_URL=.*|BLOGX_WEB_SITE_URL='https://$DOMAIN'|" \
     -e "s|^BLOGX_ADMIN_SITE_URL=.*|BLOGX_ADMIN_SITE_URL='https://$DOMAIN/admin'|" \
     -e "s|^BLOGX_ADMIN_WEB_SITE_URL=.*|BLOGX_ADMIN_WEB_SITE_URL='https://$DOMAIN'|" \
     .env
   ```

2. **准备 HTTPS 证书（二选一）**：
   - **已有证书**：把证书文件放到固定位置 `deploy/state/nginx/cert/domain.pem`（完整证书链）和 `domain.key`，并给私钥设 `chmod 600`。
   - **没有证书（免费自动签发 + 自动续期）**：回到仓库根目录跑一句即可（脚本会自动装 `acme.sh` 并申请 Let's Encrypt 证书）：
     ```bash
     bash scripts/issue-cert.sh --email 你的邮箱 --domain 你的域名
     ```

3. **串行构建并启动**（小内存服务器别直接 `up -d --build`，同时编译两个前端容易把机器卡死）：
   ```bash
   sudo sysctl -w vm.max_map_count=262144
   docker compose build blogx_server
   NODE_OPTIONS=--max-old-space-size=1024 docker compose build blogx_web
   NODE_OPTIONS=--max-old-space-size=1024 docker compose build blogx_admin
   docker compose up -d
   docker compose ps   # 等全部 healthy
   ```

**怎么验证成功？** 打开 `https://你的域名`（读者站）和 `https://你的域名/admin/`（管理后台）。

---

#### 路线 C：服务器无域名（先用公网 IP 试跑）

把 `1.2.3.4` 换成你的服务器公网 IP，其余启动命令同路线 B 第 3 步：

```bash
IP=1.2.3.4
sed -i \
  -e "s|^BLOGX_NGINX_ENV=.*|BLOGX_NGINX_ENV='local'|" \
  -e "s|^BLOGX_APP_ENV=.*|BLOGX_APP_ENV='dev'|" \
  -e "s|^BLOGX_WEB_SITE_URL=.*|BLOGX_WEB_SITE_URL='http://$IP'|" \
  -e "s|^BLOGX_ADMIN_SITE_URL=.*|BLOGX_ADMIN_SITE_URL='http://$IP/admin'|" \
  -e "s|^BLOGX_ADMIN_WEB_SITE_URL=.*|BLOGX_ADMIN_WEB_SITE_URL='http://$IP'|" \
  .env
```

> 为什么这里 `BLOGX_APP_ENV` 要写 `dev`？因为写成 `production` 会要求浏览器只在 HTTPS 下保存登录 Cookie，纯 HTTP 访问会出现「登录成功但一刷新就掉登录」。等以后域名备案好了，按路线 B 改回 `production` 并放好证书重启即可，数据全部保留。

---

## 二、首次登录与后台必配清单

服务启动后，**不需要再去改 `.env` 或重启容器**——站点绝大多数功能和开关都在管理后台里热更新，点「保存」立刻生效。

### 第 1 步：创建第一个管理员账号

打开 `http(s)://你的地址/admin/`（**带尾斜杠**）：
- **最简单的方式**：数据库里还没有管理员时，页面会自动跳到一次性初始化页 `/setup`，填用户名和 8 位以上密码即可（首个管理员创建后 `/setup` 会永久关闭）。
- **或者用命令行创建**：
  ```bash
  docker compose exec blogx_server /app/server -f config/settings.yaml \
    -t user -s create -user-role admin -user-username 账号名 -user-password 至少8位密码
  ```

### 第 2 步：按顺序配通核心功能（新手通关路线）

| 顺序 | 后台菜单位置 | 要配什么 | 不配会怎样 / 怎么验证通了 |
| --- | --- | --- | --- |
| **1** | **站点配置 → 基础与内容修改与发布** | 填备案号、SEO 信息；若做纯个人博客，关掉「允许非管理员发文 / 建草稿」 | 不配也能用，只是页脚无备案号；改完刷新首页立刻可见 |
| **2** | **站点配置 → AI 助手** | 在「模型与供应商」填 API Key 并配好默认档位 → 回「基础与外观」打开总闸和浮窗开关 | 不配时读者站右下角「捏捏」呈睡着状态；配好后点捏捏提问，能流式回复即通 |
| **3** | **站点配置 → 对象存储（七牛云）** | 填 AK/SK、公开读空间名、HTTPS 加速域名、回调 `https://你的域名/api/images/qiniu/callback`（前缀保持 `myblogx` 勿改） | **图片上传只走七牛**，不配无法传头像/封面/插图；后台「媒体运营」上传一张图能预览即通 |
| **4** | **站点配置 → 邮件（腾讯云 SES）** | 在腾讯云验证发信域名 → 建发信地址 → 建含 `{{action}}`/`{{code}}`/`{{timeout}}` 变量的纯文本模板 → 填回后台 | 不配时无法用邮箱验证码注册/登录；**配通后再去「登录与发码」里打开邮箱登录开关** |
| **5** | **站点配置 → 内容过滤** | 词表支持后台直接编辑；但涉政与暴恐词条按安全规定不进仓库，需部署侧单独导入 | 完整词表生成、导入与体检步骤见 [`docs/third-party/content-filter-wordlist.md`](./docs/third-party/content-filter-wordlist.md) |

> **小贴士：七牛图片域名怎么自动配 HTTPS？**
> 网站开了 HTTPS 后，图片域名也必须配 HTTPS（否则浏览器拦截）。因为域名 CNAME 指向七牛，需用 DNS-01 自动签发并推送到七牛：
> ```bash
> ~/.acme.sh/acme.sh --issue --dns dns_volcengine -d image.你的域名 --keylength 2048
> # 把 QINIU_AK / QINIU_SK / CDN_DOMAIN / KEY_FILE / CHAIN_FILE 写进 /etc/blogx/qiniu/env（chmod 600）
> ~/.acme.sh/acme.sh --install-cert -d image.你的域名 \
>   --key-file /etc/blogx/qiniu/image.key --fullchain-file /etc/blogx/qiniu/image.pem \
>   --reloadcmd 'set -a; . /etc/blogx/qiniu/env; bash /opt/blogx/scripts/qiniu-cert-sync.sh'
> ```

---

## 三、本地开发与代码提交

### 3.1 仓库长什么样

```text
my_blogx/
├── backend/         # Go 后端（Gin + GORM + eino 智能体 + CDC/ES 同步）
├── frontend/        # 读者站（Nuxt 4 + Tailwind，首页与文章页 SSR，其余 SPA）
├── frontend_admin/  # 管理后台（Nuxt 4 + Naive UI，全 SPA，路径前缀 /admin/）
├── deploy/          # Docker Compose 编排与 Nginx/MySQL/ClickHouse 配置
├── skills/          # 后端启动时读取的线上 AI 策略文本（口吻/评分/机审）
├── scripts/         # 提交前门禁、契约检查、词表构建、证书脚本
└── docs/            # 架构文档、26 条 ADR 决策记录与第三方词表声明
```

### 3.2 本地起开发环境（前后端热重载）

```bash
# 1. 用 Docker 只起数据库/缓存等基础设施
cd deploy/compose/local
cp env.example .env   # 填好本地密码
docker compose up -d

# 2. 准备后端环境变量、建表、建 ES 索引并启动后端（监听 :8080）
cd ../../..
cp .envrc.example .envrc   # 替换密码，确认 BLOGX_SKILLS_DIRS='../skills'
cd backend
go run ./cmd/server -f config/settings.yaml -db
go run ./cmd/server -f config/settings.yaml -es -s ensure
go run ./cmd/server -f config/settings.yaml

# 3. 另开两个终端启动前端
cd frontend       && corepack pnpm install && corepack pnpm dev   # http://127.0.0.1:3000
cd frontend_admin && corepack pnpm install && corepack pnpm dev   # http://127.0.0.1:3001/admin/
```

### 3.3 改了接口别忘同步契约

前后端**唯一耦合点**是后端自动生成的 OpenAPI 文档（禁止手改前端 `openapi.d.ts`）。只要改了 Go 接口或请求/响应结构，依次跑这四句：

```bash
cd backend && make openapi                        # 生成 backend/docs/swagger.json
cd ../frontend && corepack pnpm openapi:types     # 生成读者站 TS 类型
cd ../frontend_admin && corepack pnpm openapi:types # 生成后台 TS 类型
node scripts/check-contract-freshness.mjs         # 检查没有漏生成或静默失败
```

### 3.4 提交 PR 前跑门禁

```bash
bash scripts/check.sh            # 全量检查（和 CI 口径一致）
bash scripts/check.sh backend    # 只查后端
bash scripts/check.sh frontend   # 只查两个前端
```

> `main` 分支受保护，所有改动请开新分支提 PR，等 CI 全绿后再合并（详见 [`AGENTS.md`](./AGENTS.md)）。

---

## 四、线上更新、日常运维与常见问题

### 4.1 线上发版标准步骤（防 3.6G 小内存机卡死）

```bash
cd /opt/blogx/deploy/compose/production

# 1. 先看余量、备份旧镜像标签（方便秒级回滚）
free -h && df -h
docker tag blogx-server:production blogx-server:$(date +%Y%m%d)-pre

# 2. 拉代码 → 先停容器（千万别加 -v！）→ 逐个串行构建 → 拉起
git pull --ff-only
docker compose down
docker compose build blogx_server
# 内存紧张时可先停 es 和 clickhouse 腾 1.5G 再编前端
NODE_OPTIONS=--max-old-space-size=768 docker compose build blogx_web
NODE_OPTIONS=--max-old-space-size=768 docker compose build blogx_admin
docker compose up -d
docker compose ps   # 等全部 healthy

# 3. 每次更新必跑一次 -db（幂等：自动建新表、补新列、迁移配置）
docker compose exec blogx_server /app/server -f config/settings.yaml -db
```

> **如果改了文章搜索字段**：再补跑两句重建并回填 ES 索引：
> `docker compose exec blogx_server /app/server -f config/settings.yaml -es -s init`
> `docker compose exec blogx_server /app/server -f config/settings.yaml -es -s article-sync`

### 4.2 常用后台维护命令速查

所有命令都通过 `docker compose exec blogx_server /app/server -f config/settings.yaml <参数>` 执行：

| 参数 | 干什么用 |
| --- | --- |
| `-db` | 建表、补列与配置迁移（可放心重复执行） |
| `-es -s <ensure\|init\|article-sync>` | ES 索引检查 / 重建 / 从 MySQL 全量回填 |
| `-t imagegc` / `-t imagegc -apply` | 扫描孤儿图片（默认只出清单，加 `-apply` 真删） |
| `-t reconcile -s digg [-apply]` | 清理点赞表历史软删残行 |
| `-filter-import <文件> [-filter-import-apply]` | 导入敏感词表（默认预演，加 `-apply` 写入） |
| `-filter-coverage` | 体检词表七类分布，缺涉政/暴恐类目时报警 |
| `-filter-sweep [-filter-sweep-apply]` | 扫描并清洗存量文本里的敏感词 |
| `-role <api\|river\|image-ref\|cron\|worker\|all>` | 拆分进程角色（单机默认 `all`；`cron` 与 `river` 只能跑单实例） |

### 4.3 备份、回滚与高频故障排查

- **备份**：导出 MySQL 用 `docker compose exec mysql-master mysqldump -u"$BLOGX_DB_USER" -p"$BLOGX_DB_PASSWORD" "$BLOGX_DB_NAME" > backup.sql`；`deploy/state/api/var/` 存着数据同步位点，**不要手删**。
- **回滚**：把 `.env` 里的镜像 tag 改回发版前打的标签，执行 `docker compose up -d --no-build`。
- **遇到问题先查这四条**：
  1. **HTTP 能打开，HTTPS 一直转圈超时**：去云厂商控制台检查安全组是否单独放行了 **443** 端口。
  2. **发版后接口报错 `Unknown column`（Error 1054）**：漏跑了发版第 3 步的 `-db` 命令，补跑一次即可。
  3. **发了新文章但搜索搜不到**：检查 `.env` 里 `BLOGX_RIVER_MYSQL_PASSWORD` 是否等于 `BLOGX_DB_PASSWORD`，再去后台「日志 → 死信重投」看看有没有失败记录。
  4. **小内存服务器构建一半 SSH 断了、网站 502**：机器内存耗尽自动重启了；用 `docker images` 看镜像的 `CREATED` 时间确认编完没有，编前端前先 `docker compose stop es clickhouse` 腾出内存再串行编。
