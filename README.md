# blogx

一个可以自己部署的博客 / 社区系统：Go 写的 API，两个独立的 Nuxt 前端（读者站、管理后台），外加 MySQL 主从、Redis、Elasticsearch、ClickHouse 这一套基础设施。

---

## 一、快速开始

可以选择让 agent 使用 ssh 的形式控制你的服务器，快速自动部署这个项目，并指引你去配置好各项配置。

如果你想自己动手部署，则可以看以下指导内容进行部署。

### 准备工作

这次准备工作的允许环境为 `Ubutu 22.04 LTS`

#### 装 Docker（已装可跳过）

```bash
curl -fsSL https://get.docker.com | sudo sh
sudo usermod -aG docker "$USER" && newgrp docker
docker compose version                  # 输出 v2.x 才继续
```

#### 拉取代码仓库，进入编排目录

```bash

git clone https://github.com/Jenlybein/NewblogX.git blogx
cd blogx/deploy/compose/production
```

#### 生成配置文件

生成 .env 并填好所有密钥，这里可以修改各种密钥，默认是随机生成（数据库、redis、es、clickhouse）

```bash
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

几条注意事项：

- `BLOGX_REDIS_USERNAME` 必须留空（Redis 只配了 `requirepass`，没有 ACL 账号），上面已经处理。
- 两个 `*_RIVER_MYSQL_PASSWORD` 必须等于 `BLOGX_DB_PASSWORD`。填错**不报错**，只表现为"搜索永远搜不到新文章"。

### 三条拉起服务的路

三条路的开头一样：装 Docker、取代码、把密钥填进 `.env`。差别只在"站点地址"那几个变量，以及要不要证书。

照你的情况选一条路，全程复制粘贴。

| 场景                | 用在什么时候                 | 起来之后访问       |
| ------------------- | ---------------------------- | ------------------ |
| **1. 本地 Docker**  | 在自己电脑上看效果、改样式   | `http://localhost` |
| **2. 服务器 HTTPS** | 域名已备案、有证书，正式对外 | `https://你的域名` |
| **3. 服务器无域名** | 备案审核中，或只想先验证功能 | `http://服务器IP`  |

### 1. 本地 Docker 拉起

在自己电脑上本地运行（Windows / macOS 的 Docker Desktop，或 Linux 的 Docker）。

**不用改任何配置**——模板默认就是 `local` 形态、`dev` 环境、`localhost` 地址。

```bash
# Linux 本机需要放开 ES 要求的内核参数；Docker Desktop 一般不用管
sudo sysctl -w vm.max_map_count=262144

docker compose up -d --build
docker compose ps                        # 等全部 healthy
```

等全部容器 healthy 之后，就可以：

- 访问 `http://localhost`（读者站）；
- 访问 `http://localhost/admin/`（后台，**注意尾斜杠**）。

数据落在 `deploy/state/`，想彻底重置就 `down` 之后删掉这个目录。

### 2. 服务器 HTTPS 拉起 Docker

前提：域名已备案，并解析到这台机器。服务器端开放 80 / 443 接口，内存 4 GB 起。

#### 修改配置文件

改 `.env`，以下命令中修改 `DOMAIN` 的值，把域名换成你的：

```bash
DOMAIN=写你的域名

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

`BLOGX_APP_ENV` 写 `production`：代码里唯一的判断就是它，只有生产环境会给 refresh Cookie 加 `Secure`。

#### 放证书

nginx 只认 `deploy/state/nginx/cert/` 下的两个固定文件名：`domain.pem`（**fullchain**，含中间证书）和 `domain.key`（私钥）。证书来源二选一，放好后执行同一段「起服务」。

##### A. 自有证书（云厂商签发 / 已有 pem + key）

这个方法适合你自己已经有证书了，只需要把证书放进对应位置即可：

```bash
mkdir -p ../../state/nginx/cert
cp 你的证书.pem ../../state/nginx/cert/domain.pem
cp 你的证书.key ../../state/nginx/cert/domain.key
chmod 600 ../../state/nginx/cert/domain.key
```

证书的 SAN 必须覆盖你要访问的域名（`https://你的域名`），否则浏览器报"证书与域名不匹配"。

还有，需要自行维护证书是否过期！

##### B. 免费证书 + 自动续期

适合还没有证书、想免费部署的用户。

仓库里带了签发脚本 `scripts/issue-cert.sh`，在仓库根目录用**部署用户**执行。

邮箱和域名用参数传，多个域名就重复 `--domain`（第一个是主域名）：

```bash
# 一般写法
bash scripts/issue-cert.sh --email 你的邮箱地址 --domain 你的域名
# 多域名写法
bash scripts/issue-cert.sh --email 你的邮箱地址 --domain 你的域名 --domain www.你的域名
```

这个脚本会先装 `acme.sh`，再用 `Let's Encrypt` 签发免费证书；之后由 acme.sh 的每日定时任务检查、到期前自动续期。

证书签发时会暂停 nginx 腾出 80 接口，签完后再重新拉起来。后续续期由 cron 负责，不用再跑脚本。

**注意**：

- *续期时*：自动任务检查到证书过期时间小于 30 天时，会自动停 nginx → 签发 → 起 nginx（这几秒访问网站会失败）→ 重载新证书。这种情况出现，是因为脚本采用的是 HTTP-01 的方法。完全不想停 nginx 就请自行改用 DNS-01 方法。
- *签发前必须*：域名的 A/AAAA 解析指向这台服务器的公网 IP、公网 80 放行、域名没有被 CDN/代理（如 Cloudflare 橙云）挡住 HTTP-01 校验。**脚本不会替你改 DNS！**

#### 起服务

首先构建容器：

```bash
sudo sysctl -w vm.max_map_count=262144

docker compose up -d --build
```

容器构建完成后，设置初始管理员账号：

```bash
MYID='换成你的账号名'
MYPSD='换成你的密码'

docker compose exec blogx_server /app/server -f config/settings.yaml \
  -t user -s create -user-role admin -user-username $MYID -user-password $MYPSD
```

等全部容器 healthy 之后，就可以：

- 访问 `https://你的域名`（读者站）；
- 访问 `https://你的域名/admin/`（后台，**注意尾斜杠**）。

### 3. 服务器无域名 Docker 拉起

域名还在备案、或者根本没有域名时用这条：**公网 IP + http**，能验证绝大部分功能。

#### 改配置文件

**改 `.env`**，把 IP 换成你的公网 IP：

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

`BLOGX_APP_ENV` 必须是 `dev`：写 `production` 会给 Cookie 加 `Secure`，而 http 下浏览器不保存它，表现是"能登录，刷新后掉登录"。

首先构建容器：

```bash
sudo sysctl -w vm.max_map_count=262144
docker compose up -d --build
```

容器构建完成后，设置初始管理员账号：

```bash
MYID='换成你的账号名'
MYPSD='换成你的密码'

docker compose exec blogx_server /app/server -f config/settings.yaml \
  -t user -s create -user-role admin -user-username $MYID -user-password $MYPSD
```

等全部容器 healthy 之后，就可以：

- 访问 `http://你的公网IP`（读者站）；
- 访问 `http://你的公网IP/admin/`（后台，**注意尾斜杠**）。

能用的：读者站、后台、搜索、评论、聊天、发文。**受影响的只有依赖域名的部分**——QQ 登录回跳、七牛上传回调（多数场景要求域名，图片上传可能暂时不可用）、邮件正文里的链接（用 `site_url` 拼，填 IP 也能跳）。

备案下来后，把上面那段 sed 换成场景 2 的（`BLOGX_NGINX_ENV` 与 `BLOGX_APP_ENV` 都写 `production`，站点 URL 用 `https://域名`），放好证书再 `docker compose up -d`，账号和数据都还在。

---

## 二、快速配置服务

服务起来之后，"站点能不能用"的开关基本都不在 `.env` 里，而在**管理后台**（地址：`https://你的域名/admin/`）：

- 入口：左侧「站点配置」分组下的八个子项，每个域一个独立路由：**站点（`/site`）/ AI 助手（`/site/ai`）/ 邮件（`/site/mail`）/ 对象存储（`/site/storage`）/ 第三方登录（`/site/oauth`）/ 日志（`/site/log`）/ 上传策略（`/site/upload`）/ 装饰（`/site/deco`）**。刷新停留在当前域，链接可直接分享给同事。
- 改完点各自的「保存」，**下一次请求就生效，不用重启容器**

这一章只走最短路径：管理员 → 站点信息 → AI → 七牛 → 邮件。

### 2.1 第一次进后台：创建管理员

如果你一开始跳过了创建默认管理员那一步，就会**没有默认账号**。这时，第一次打开 `/admin/` 会被跳到 `/setup`：

1. 填用户名、密码（**至少 8 位**）、可选邮箱（用于找回密码）；
2. 点「创建并进入登录页」，再用刚才的账号登录。

这个入口**只开放一次**：库里一旦有管理员（判断只看角色，哪怕账号被禁用），`/setup` 就永久关闭。

> 如果你是按前面「快速开始」用命令行建的号，`/setup` 已经关闭，直接登录即可。

### 2.2 站点配置

这一页的四组设置（基础信息 / 登录策略 / 发布与展示 / 内容审核）属于同一段配置，**改完点一次「保存站点配置」**即可：

| 组 | 字段 | 怎么填 |
| --- | --- | --- |
| 基础信息 | 备案号、SEO 关键词 / 描述 | 备案号显示在读者站页脚，留空则整行不显示；站点标题与 Logo 不再可自定义（品牌由读者站代码常量提供，favicon 走项目图标）；SEO 关键词用英文逗号分隔，描述给搜索引擎和分享卡片用 |
| 登录策略 | 用户名密码登录、邮箱验证码登录、QQ 登录、图形验证码；验证码有效期；发码限流；登录失败锁定 | **先配好对应服务再打开开关**：邮箱登录要先配「邮件」页，QQ 登录要先配「第三方登录」页。开了没配，用户点下去只会看到报错。数值类默认值够用 |
| 发布与展示 | 允许非管理员发布文章、允许非管理员创建草稿、显示非管理员发布文章 | 三个都**默认打开**：前两个只管普通用户（关掉后普通用户不能发布 / 不能存草稿，存量草稿仍可打开与删除），第三个关掉后读者端的列表、搜索、详情、收藏、历史与首页热门置顶都看不到"作者不是管理员"的文章（后台不受影响）。判定全在服务端，改完下一次请求即生效 |
| 内容审核 | 文章免审核、评论免审核 | 打开后发布 / 评论直接过，不进后台审核队列；单人博客建议都打开 |

新手最少要做的：填备案号与 SEO，按需打开「文章免审核」。邮箱 / QQ 登录留到后面配完服务再开。

> 「发布与展示」是这次（ADR-0015）替换掉旧「站点模式」的那张卡：站点模式从未被任何代码读取，已删除；想要"单人博客"就把前两个开关关掉。

同组的「**内容过滤**」页是全站唯一的敏感词表（文章、评论、昵称、简介、私信、合集都用它），
保存即生效、不需要重启。注意它默认**不含涉政与暴恐**两类：那两类按设计只进数据库、不进仓库，
必须由部署侧单独导入——完整步骤与验收口径见 [12.2.3](#1223-内容过滤词表的生成导入与体检)。

### 2.3 AI 助手（「AI 助手」页）

AI 是**两层开关**，只开一层不生效：

1. **添加模型配置**（页面下半部分）：点「添加配置」→ 选供应商 → 填模型与密钥 → 保存；
2. 在那条配置上点「**启用**」——同一时刻只有一条生效；
3. 回到上半部分打开「**启用 AI 助手**」总闸，顺手填昵称 / 头像 / 简介。

站点级参数（上半部分）可以修改模型的使用配置：请求超时、最大输入字符、每日配额（`0` = 不限）、采样温度。

**密钥保存后显示 `******`，原样保存 = 不修改。**

验证：打开读者站，点右下角的**捏捏（Jelly）**问一句，能流式回答就通了；后台「数据概览」的 AI token 消耗、日志中心「AI 调用」Tab 也能看到调用记录。

### 2.4 七牛云对象存储（「对象存储」页）

图片上传**只有七牛这一条路径**（没有本地兜底），所以要用文章配图必须先配它。控制台侧一次做完：

1. 建空间，记下空间名与**区域**；空间访问控制设**公开读**；
2. 「密钥管理」里拿 AK / SK；
3. 给空间绑一个加速域名（如 `image.example.com`）：按七牛给的 CNAME 去 DNS 加记录，**回七牛点「验证」**——只加解析不点验证，域名不生效；
4. 后台「对象存储」页填：

| 字段 | 填什么 |
| --- | --- |
| 启用七牛云存储 | 开 |
| AccessKey / SecretKey | 七牛 AK / SK。SK 保存后显示 `******`，**留 `******` = 不修改** |
| Bucket | 空间名（如 `myblogx`） |
| 访问域名 | `https://image.example.com`（**带协议头**，且域名得真的配了 HTTPS） |
| 存储区域 | 与空间区域一致；选错不报错，只表现为传不上去 |
| 对象 key 前缀 | 默认 `myblogx`，**别改**：图片引用关系靠它从 URL 反解 object key |
| 单图上限 / 凭证有效期 | 默认 5 MB / 1800 秒；有效期别低于上传耗时，慢网大图可调大（过期会回 401） |
| 上传回调地址 | `https://你的域名/api/images/qiniu/callback`，**必须 HTTPS 且证书覆盖该域名**；留空 = 不启用回调，上传任务会一直 pending |

保存即生效（运行时配置现读，不用重启）。验证：后台「媒体运营」上传一张图，能显示且直链能打开就通了；文章封面 / 配图走同一条链路。

> **封面在上传前就定形**：轮播、文章、合集封面在后台选完图后先按 **16:9 居中裁切并降采样**，预览确认后才上传**定形后的新文件**；原图不上传、不入库。读者端固定居中渲染，没有"焦点 / 缩放 / 取景"可调（详见 [ADR-0013](docs/adr/0013-banner-framing-as-parameters.md)）。头像同理，按 1:1、256 边长、PNG 定形后上传。

#### 2.4.1 七牛云域名配置 HTTPS

注意，如果你的网站使用了 HTTPS，那么图片链接就无法再使用 HTTP——浏览器会强制升级到 HTTPS（否则会被 mixed content 拦掉）。

所以，七牛云的图片链接域名在这种情况下，最终要配证书。

此时无法使用 HTTP-01 的方式来配置证书（它 CNAME 到七牛，HTTP-01 的验证文件落不到你的服务器）。

只能用 **DNS-01** 方式：先改开头的四个变量（你的邮箱、七牛云获取的 AK/SK、你在七牛云设置的第三方域名），再执行下面三步，之后续期全自动：

```bash
MYMAIL=你的邮箱
MYDOMAIN=你七牛云设置的第三方域名
MY_AK=七牛云获取的AK
MY_SK=七牛云获取的SK

# 0) 没装 acme.sh 先装（已装过跳过）
curl https://get.acme.sh | sh -s email=$MYMAIL

# 1) DNS-01 签发；示例用火山引擎，其它服务商换对应 --dns 插件
~/.acme.sh/acme.sh --issue --dns dns_volcengine -d $MYDOMAIN --keylength 2048

# 2) 凭据与证书路径放一个文件里（不进 git，权限 600）
mkdir -p /etc/blogx/qiniu
cat > /etc/blogx/qiniu/env <<'EOF'
QINIU_AK=$MY_AK
QINIU_SK=$MY_SK
CDN_DOMAIN=$MYDOMAIN
KEY_FILE=/etc/blogx/qiniu/image.key
CHAIN_FILE=/etc/blogx/qiniu/image.pem
EOF
chmod 600 /etc/blogx/qiniu/env

# 3) 落盘 + 立刻推给七牛并绑定；以后每次续期都会自动重跑这条 --reloadcmd
~/.acme.sh/acme.sh --install-cert -d $MYDOMAIN \
  --key-file       /etc/blogx/qiniu/image.key \
  --fullchain-file /etc/blogx/qiniu/image.pem \
  --reloadcmd      'set -a; . /etc/blogx/qiniu/env; bash /opt/blogx/scripts/qiniu-cert-sync.sh'
```

路径里的 `/opt/blogx` 换成服务器上仓库的实际目录。

### 2.5 邮件（腾讯云 SES，「邮件」页）

邮箱验证码登录、注册、找回密码、绑定邮箱都靠它。腾讯云 SES **默认只支持模板发信**：邮件正文是控制台里审核通过的一个模板，程序只往里塞三个变量。所以这里分两头准备——先在腾讯云控制台备齐四样东西，再回后台「邮件」页填。

#### 2.5.1 腾讯云控制台：域名、发信地址、模板、密钥

打开[邮件推送控制台](https://console.cloud.tencent.com/ses)（首次进入按提示开通服务），按顺序做完四步（每账号 1000 封不限有效期的免费额度；新账号日额度初始 500 封、可提升；超出按量付费）：

1. **验证发信域名**：「邮件配置 → 发信域名 → 新建发信域名」，填一个你有管理权限的域名（子域名也行，如 `mail.example.com`）。提交后点「验证」，按弹窗给的记录值去 DNS 加 **4 类记录：MX、SPF（TXT）、DMARC（TXT）、DKIM（TXT）**，回来点「提交验证」，状态变成**验证通过**才算过。DNS 生效要 5 分钟到 2 小时，别急着反复点。
   **别填企业邮箱域名**（会和它的 SPF / MX 记录打架）；域名没验证，后面全都白搭。
2. **建发信地址**：「邮件配置 → 发信地址 → 新建」，选上一步的域名，填前缀和发件人别名，得到 `noreply@mail.example.com`。每个域名最多 10 个发信地址。
3. **建验证码模板**：「邮件配置 → 发信模板 → 新建」，填模板名称（如「验证码」），模板类型选**纯文本**，正文照抄下面 2.5.2 的示例（想发 HTML 版，就把这段文字套进简单的 HTML 里，别引外部 CSS），提交等审核。
4. **拿 API 密钥**：右上角账号 → [访问管理 → 访问密钥 → API 密钥管理](https://console.cloud.tencent.com/cam/capi) → 新建密钥，得到 **SecretId / SecretKey** 当场存好，关掉就查不到了。建议建个只授予「邮件推送」权限的子用户来拿密钥，别用主账号。

> 地域只有**广州** `ap-guangzhou` 和**中国香港** `ap-hongkong` 两个，买在哪就填哪。填错不会提示"地域不对"，只会得到一句看不懂的 API 报错。国际站账号不同：Endpoint 要填 `ses.intl.tencentcloudapi.com`、地域用 `ap-singapore`——后台地域下拉目前只有国内两站，国际站需要自己补这个选项。

#### 2.5.2 模板怎么写

模板正文里用 `{{变量名}}` 占位。本项目只会传下面三个变量，**名字必须一字不差**（区分大小写，花括号里不能加空格）：

| 变量 | 发信时的值 |
| --- | --- |
| `{{action}}` | 场景名 |
| `{{code}}` | 验证码 |
| `{{timeout}}` | 有效期，单位分钟 |

**模板正文**（纯文本，直接粘贴）：

```text
【{{action}}验证码】

您好，你正在技术博客进行「{{action}}」操作。为确认是本人操作，请把下面的验证码填进页面：

    {{code}}

验证码 {{timeout}} 分钟内有效，且只能使用一次，请勿泄露给他人。我们的工作人员不会向你索要验证码。

如非本人操作，忽略这封邮件即可，账号不会受到任何影响。

本邮件由系统自动发送，请勿直接回复。
```

示例里的「技术博客」换成你的站点名即可，其余文字别删太多——模板要有足够正文才能过审。

#### 2.5.3 后台「邮件」页填什么

| 字段 | 填什么 |
| --- | --- |
| SecretId / SecretKey | 2.5.1 第 4 步拿到的两个值。SecretKey 保存后显示 `******`：**留 `******` = 不修改**，清空 = 删掉密钥 |
| 地域 | 国内站：`ap-guangzhou` / `ap-hongkong`；国际站：`ap-singapore`（下拉暂无此项，见 2.5.1 末尾的说明） |
| Endpoint（国际站才需要改） | 留空用默认 `ses.tencentcloudapi.com`；国际站账号填 `ses.intl.tencentcloudapi.com` |
| 发信地址 | 2.5.1 第 2 步的完整地址，如 `noreply@mail.example.com`；域名没验证会报 `FailedOperation.NotAuthenticatedSender` |
| 发件人显示名 | 站点名，如「技术博客」。它同时出现在收件箱的发件人和邮件主题里 |
| 验证码模板 ID | 2.5.1 第 3 步拿到的那个数字；`0` 等于没配，发信直接失败 |
| 单次调用超时（秒） | 默认 10。发信卡住时用户请求也会跟着卡这么久，别往大调 |

保存即生效：下一次发信就读新配置，不用重启容器。

后台「日志中心」里能看到 `邮件发送失败: ...` 的错误行（带原始错误码）。验证码有效期与发码限流也在「站点 → 登录策略」里调，默认 5 分钟有效、单邮箱 60 秒 1 次、单 IP 60 秒 10 次。

---

## 三、它由什么组成

| 目录 | 是什么 | 技术栈 | 默认端口 |
| --- | --- | --- | --- |
| `backend/` | HTTP API + 后台 worker | Go 1.25 · Gin · GORM | 8080 |
| `frontend/` | 读者站（文章、搜索、消息中心、历史、创作台、聊天） | Nuxt 4 · Vue 3 · Naive UI · Pinia | 3000 |
| `frontend_admin/` | 管理后台，挂在 `/admin/` | Nuxt 4 · Vue 3 · Naive UI | 3001 |
| `deploy/` | Dockerfile / compose / nginx 模板 | Docker Compose v2 | 80 / 443 |
| `scripts/` | 本地门禁脚本 | Bash | — |
| `frontend*/env/` | 前端按 profile 分文件的环境变量 | — | — |

运行期依赖五个基础设施：**MySQL 8.0**（一主一从，读写分离）、**Redis 7.4**（缓存、计数、限流、会话）、**Elasticsearch 7.12**（文章搜索，装了 IK 中文分词）、**ClickHouse 25.3**（结构化日志库）。

### 3.1 读者站的两个顶级页：消息中心与浏览历史

| 路由 | 是什么 | 渲染 / 鉴权 | 旧路径 |
| --- | --- | --- | --- |
| `/messages` | 消息中心，五个子项：`comments`（评论与回复）/ `digg`（点赞与收藏）/ `system`（系统通知）/ `global`（全局通知）/ `chat`（私信）。`/messages` 自身落到默认子项 | `ssr: false` + `auth` | `/studio/inbox` → 按 `tab` / `group` 语义重定向（客户端中间件，不是服务端 301） |
| `/history` | 浏览历史：时间轴（今天 / 昨天 / 近一周 / 更早）+ 卡片栅格、标题搜索、清空、批量选删、游标分页 | `ssr: false` + `auth` | `/studio/history` → 服务端 301 到 `/history`（客户端中间件兜底） |

顶栏两个入口（只在登录后出现）：

- **消息中心**：悬浮 / 键盘聚焦展开五个子项，子项右侧显示未读数。`≥1024px` 是图标 + 文字；`640–1023px` 只留图标 + 红点；`<640px` 整体收进折叠面板。
- **历史**：普通链接，悬浮不展开面板。`≥1280px` 在动作区常显；`640–1279px` 收进头像菜单；`<640px` 收进折叠面板。

两个页面都是**私人数据**：不进 SSR 白名单（渲染边界唯一来源 `frontend/shared/readerRenderingBoundary.ts`），也不进匿名 SSR 缓存；概念见 [GLOSSARY · 渲染边界](GLOSSARY.md) 与 [GLOSSARY · 消息中心](GLOSSARY.md)。

**浏览历史的数据策略**：同一篇文章只留一条（再次浏览刷新时间并顶到最前）；超过 **90 天**的记录由每日任务（`04:10`，`-role` 含 `cron` 的进程）**软删** —— 与用户手动「移出历史」同一语义，误清可回滚。保留期是**数据策略**（会真实让用户历史消失），不是可随手调的风格参数；改它要同步改发布说明。

---

## 四、请求是怎么流向的

线上只有 nginx 一个入口，其余容器都不对外暴露端口：

```
浏览器
  │
  ▼
nginx :80 / :443          ← 唯一入口，其余容器都不对外暴露端口
  ├── /             → blogx-web   :3000   读者站（SSR）
  ├── /admin/       → blogx-admin :3001   管理后台（SPA）
  ├── /api/         → blogx-server:8080   HTTP API
  ├── /api/chat/ws  → blogx-server:8080   WebSocket（聊天）
  └── /uploads/     → blogx-server:8080   静态图片

blogx-server（Go）
  ├── MySQL 主库 ──binlog(river)──► Elasticsearch   （写作落 MySQL，搜索走 ES）
  ├── MySQL 从库                                     （读请求，读写分离）
  ├── Redis                                          （缓存 / 计数 / 限流 / 会话）
  └── 日志 ──批量──► ClickHouse                      （失败落 logs/wal，恢复后重放）
```

两条**异步链路**值得单独说明，因为它们决定了"数据不一致时该看哪"：

1. **MySQL → ES（river）**：进程假装成一个 MySQL 从库，读 binlog 把文章/用户/分类等表同步到 ES。写作走 MySQL，搜索走 ES，中间有延迟是正常的。
2. **日志 → ClickHouse**：日志先进有界内存队列，批量写 ClickHouse；写失败落 `logs/wal` 本地兜底目录，恢复后自动重放。所以日志"晚几秒出现"不是故障。

另外有一个**事务型发件箱**（`outbox_event_models`）：领域事件先落库再投递，保证"业务写成功、事件一定不会丢"。它独立于 river 运行。

---

## 五、环境准备

| 工具 | 版本要求 | 说明 |
| --- | --- | --- |
| Go | 1.25+ | `go.mod` 声明 1.25.1 |
| Node.js | 20.12+（建议 22） | 两个前端 `engines` 要求 `>=20.12.0` |
| pnpm | **10.33.0** | 用 `corepack` 锁定，不要用系统全局版本 |
| Docker | 24+ | 本地基础设施与部署都用它 |
| Docker Compose | v2（`docker compose`，不是 `docker-compose`） | — |

前端包管理器**必须走 corepack**。原因不是洁癖：`package.json` 里写死了 `packageManager: pnpm@10.33.0`，Windows 上系统级 pnpm（12.x）装依赖时不建符号链接，会得到一堆找不到模块的报错。

```bash
corepack enable
corepack prepare pnpm@10.33.0 --activate
```

> **Windows 额外注意**：后端测试用 sqlite，需要 CGO，因此需要 gcc（`scoop install mingw`）。
> 跑门禁时脚本会自动把 Go 和 mingw 拉进 PATH，但**必须带 `CGO_ENABLED=1`**，否则后端测试全是红的。

---

## 六、配置

配置分三层，判据只有一句：**改它会不会影响"进程怎么跑"**。

### 6.1 三层配置的分工

```
第一层  BLOGX_* 环境变量         ← 基础设施与进程级：库、缓存、JWT、监听地址、日志目录、CDC
            │
            ▼  占位符替换（${VAR}）
第二层  backend/config/settings.yaml            ← 进程级基线（不含业务配置）
        backend/config/site_default_settings.yaml ← 站点业务默认值（字面量，无环境变量）
            │
            ▼  首次启动写入数据库
第三层  数据库 runtime_config_models 表         ← 后台「站点」分组下八个域改的是这里，以此为准
```

关键点：

- **业务配置不在环境变量里**。邮件（腾讯云 SES）、AI、对象存储、QQ 登录、登录策略、日志策略、上传策略，一共 52 个 `BLOGX_*` 已删除，改成在**管理员后台**配置：容器拉起来 → 打开后台 → 第一次进后台时设置管理员密码 → 「站点」分组下八个域里填。改完即时生效，不用重启容器。
- **`settings.yaml` 里剩下的全是 `${BLOGX_*}` 占位符**，没设变量会直接 panic 并告诉你缺哪几个——这是特性：宁可起不来，也别带着半套配置跑。剩下的是自举必需项（没有 DB 地址就连不上装配置的那张表）。
- **`site_default_settings.yaml` 全是字面量**，只在数据库还没有该配置段时作为初始值写入。之后以数据库为准；想回到默认值，清掉对应的运行时配置记录（`runtime_config_models` 里按 `name` 删一行）。
- **`.env` / `.envrc` 都不进仓库**（`.gitignore` 已排除），模板是 `.envrc.example`（跑在宿主机上，带 `export` 前缀）和 `deploy/compose/production/env.example`（跑在容器里，无前缀）。两份键名一致，**唯一必须不同的一项是 `BLOGX_APP_HOST`**：宿主机用 `127.0.0.1`，容器内必须 `0.0.0.0`。改密码或 JWT 时两处要一起改。

设计说明与代价见 [`docs/architecture/configuration.md`](docs/architecture/configuration.md)；
AI 的模型配置（多条供应商 + 启用其一）是独立一张表，见
[`docs/architecture/ai-integration.md`](docs/architecture/ai-integration.md)。

### 6.2 后端必填变量

完整清单见 `deploy/compose/production/env.example`（约 50 项，含注释）。**真正必须自己填的只有下面这些**，其余可以照抄示例值：

| 变量 | 作用 | 不填的后果 |
| --- | --- | --- |
| `BLOGX_JWT_SECRET` | 登录态签名密钥 | 泄露 = 任何人都能伪造登录态。**必须换成高强度随机串** |
| `BLOGX_JWT_ISSUER` | 签发者标识 | 用示例值也能跑，但建议改 |
| `BLOGX_DB_PASSWORD` | MySQL 业务账号密码 | 示例是 `******` |
| `BLOGX_DB_REPL_USER` / `BLOGX_DB_REPL_PASSWORD` | 主从复制账号 | 从库连不上，读写分离失效 |
| `BLOGX_REDIS_PASSWORD` | Redis 密码 | 容器渲染配置时用到 |
| `BLOGX_ES_PASSWORD` | ES `elastic` 用户密码 | 健康检查、river 都会失败 |
| `BLOGX_CLICKHOUSE_PASSWORD` | ClickHouse 密码 | 日志写不进去（会落本地 WAL） |
| `BLOGX_APP_ENV` | `dev` / `test` / **`production`** | `production` 给 refresh Cookie 加 `Secure`；`prod` 是旧写法（仍兼容，启动日志会告警）；http 环境必须是 `dev` |
| `BLOGX_GIN_MODE` | `debug` / `release` | 生产用 `debug` 会打印大量 SQL 与调试信息 |
| `BLOGX_APP_HOST` | 监听地址 | **容器内必须是 `0.0.0.0`**（见下方陷阱） |
| `BLOGX_NGINX_ENV` | 部署形态开关，见 [11.2](#112-nginx-的四种形态) | 决定 nginx 是否要求域名与证书 |
| `BLOGX_NGINX_SERVER_NAME` | 覆盖 nginx `server_name`，留空用形态默认值 | 只影响日志与 `nginx -T` 里的域名；单 server 块下不影响访问 |

还有两条**联动关系**，不填错也不报错，只表现为"某个功能莫名其妙不工作"：

- `BLOGX_RIVER_MYSQL_PASSWORD` 与 `BLOGX_IMAGE_REF_RIVER_MYSQL_PASSWORD` 必须等于 `BLOGX_DB_PASSWORD`（两个 river 都用业务账号连主库读 binlog）。填错的表现：服务一切正常，但**搜索永远搜不到新文章**。
- `BLOGX_REDIS_USERNAME` 必须留空。Redis 侧只配了 `requirepass`，没有 ACL 账号，填任何名字都会认证失败。

生成密钥：

```bash
# 任意一种都行，够长够随机即可
openssl rand -base64 48
head -c 48 /dev/urandom | base64
```

> **`BLOGX_APP_HOST` 是这两份模板里唯一"必须不一样"的值**，也是历史上最容易出错的一处：
> 容器内的进程监听 `127.0.0.1` 时，服务只在容器自己的回环上存在，nginx 经 `blogx_network`
> 访问 `blogx_server:8080` 会被连接拒绝。症状极阴——`/api/` 全部 502，而 `docker compose ps`
> 显示所有容器都 healthy（健康检查是容器内回环发起的，看不出来）。`env.example` 已默认写成
> `0.0.0.0`；`.envrc.example` 保持 `127.0.0.1`，因为那是宿主机上的 `go run`。

### 6.3 第三方服务（按需开启）

这一组**不再用环境变量**，全部在管理员后台「站点」页配置。不配也能跑，只是对应功能不可用：

| 后台页面 | 功能 | 关闭 / 未配时 |
| --- | --- | --- |
| 邮件（腾讯云 SES） | 邮箱验证码登录、注册、绑定邮箱 | 「站点 → 登录策略」里的邮箱登录默认是**关的**；没配 SES 就打开，用户点「获取验证码」会直接报错 |
| 第三方登录（QQ 互联） | QQ 登录 | 读者站目前没有 QQ 登录入口，配好也不生效（链路待补） |
| 对象存储（七牛云） | 图片上传（文章配图） | 上传接口返回「站点未启用图片上传」。**没有本地上传兜底**：`/uploads` 只是静态路由，代码里没有写入它的逻辑。接入步骤与证书自动化见[第十六章](#十六七牛云接入与证书自动化) |
| AI 助手 | 站内 AI 助手（搜索/润色/元信息/评分） | 默认关闭。这里有两层：**总闸**（启用 AI 助手）+ **模型配置列表**里启用其中一条，两者都满足才可用 |
| AI 助手 → 模型配置 | 供应商与密钥 | 支持 OpenAI / Claude / Gemini / 火山方舟 / DeepSeek / 通义千问 / 百度千帆 / OpenRouter，可并存多条、启用一条。没有启用的配置时调用会报「还没有启用的模型配置」 |
| 站点 → 登录策略 | 登录方式、验证码、限流与失败锁定 | 只留用户名密码登录也能正常用 |
| 日志 | 日志级别、请求日志、查询限额、清理窗口 | 级别即时生效；日志**目录**与输出格式是进程级的，UI 上只读 |
| 上传策略 | 允许上传的图片格式白名单 | 白名单是整体替换，删一项保存后该格式立刻不能传 |

邮件用的是腾讯云 SES 的 `SendEmail`，**默认只支持模板发信**：正文由控制台审核过的模板渲染，
后台只填模板 ID。四个场景（注册 / 重置密码 / 绑定邮箱 / 邮箱登录）共用同一模板，
变量是 `action` / `code` / `timeout`。地域只支持 `ap-guangzhou` / `ap-hongkong`（国际站账号另有一套：endpoint 与 `ap-singapore`）。
**密钥在哪拿、模板正文怎么写（含可直接粘贴的示例）见 [2.5](#25-邮件腾讯云-ses邮件页)。**

AI 的 Base URL 必须是 **Chat Completions 风格**的完整地址（例如 `https://api.openai.com/v1/chat/completions`），不是 base 域名——填错表现为 404 而不是参数错误。

还有两个 CDC（MySQL → ES / 图片引用）**仍然由环境变量控制**，因为它们决定要不要起一个 binlog 消费者，属于"进程怎么跑"：

| 变量 | 作用 | 关闭后 |
| --- | --- | --- |
| `BLOGX_RIVER_ENABLED` | MySQL → ES 同步 | 搜索功能不可用（索引不会更新） |
| `BLOGX_IMAGE_REF_RIVER_ENABLED` | 图片引用关系同步 | 图片引用统计不准 |

### 6.4 前端配置：profile 机制

两个前端都不读 `.env`，而是读 `env/<profile>.env`，并叠加 `env/common.env` 的公共默认值。**profile 由 `pnpm dev` / `pnpm build` 脚本注入**：

```bash
cd frontend
pnpm dev                  # = dev:local-local（本地前端 + 本地后端）
pnpm dev:local-test       # 本地前端 + 远程测试后端
pnpm build:test
pnpm build:production
```

| profile | 读者站含义 | 后台含义 |
| --- | --- | --- |
| `local-local` | 前端 dev:3000 + 后端 `127.0.0.1:8080` | 前端 dev:3001 + 后端 `127.0.0.1:8080` |
| `local-test` | 本地前端 + 远程测试环境 | 本地前端 + 远程测试环境 |
| `test` | 构建给 `blog.gentlybeing.cn` | 同左 |
| `production` | 构建给 `blogx.gentlybeing.cn` | 同左 |

`frontend/env/*.env` 里可写的键：

| 键 | 说明 |
| --- | --- |
| `BLOGX_WEB_SITE_URL` | 站点自身对外地址（用于 SEO、分享链接） |
| `BLOGX_WEB_API_UPSTREAM` | 后端地址。dev 时是 vite 代理目标，SSR 时是 Node 侧请求目标 |
| `BLOGX_WEB_API_BASE` | 浏览器侧 API 前缀，默认 `/api` |
| `BLOGX_WEB_WS_PATH` | WebSocket 路径，默认 `/api/chat/ws` |
| `BLOGX_WEB_ASSET_PROXY_BASE` | 图片资源前缀，默认 `/uploads` |

后台额外有 `BLOGX_ADMIN_BASE_URL`（默认 `/admin/`）和 `BLOGX_ADMIN_WEB_SITE_URL`（跳回读者站用）。

> **为什么每份 env 只能写本应用的键？**
> `nuxt.config.ts` 里有一道**前缀白名单**：读者站只接受 `BLOGX_WEB_*` / `NUXT_*`，后台只接受 `BLOGX_ADMIN_*` / `NUXT_*`，其余直接忽略。
> 这来自一个真实事故：env 文件早年从后端配置抄过来，于是 `BLOGX_JWT_SECRET` 被无差别注入了前端进程环境——浏览器拿不到，但服务端日志、错误上报里可能带上。白名单从源头堵住这条路。

> **容器部署时前端不用重新构建。** compose 在**运行期**把 `BLOGX_WEB_*` / `BLOGX_ADMIN_*` 映射成 Nuxt 标准的 `NUXT_*` 变量（见 `deploy/compose/production/docker-compose.yml` 的 `blogx_web` / `blogx_admin` 段），所以同一个镜像可以换环境复用。唯一不能变的是后台的 `/admin/` 路径——它是构建期约束，改了静态资源路径会对不上。

---

## 七、本地开发

有两种玩法，**推荐第二种**：基础设施用 Docker，应用在宿主机跑。改代码能热更新，断点也能打。

### 7.1 第一步：起基础设施

```bash
cd deploy/compose/local
cp ../production/env.example .env    # 端口已按本地口径写好（从库 3307）
# 编辑 .env，至少填 DB / Redis / ES / ClickHouse 的密码
docker compose up -d
```

本地编排会把这些端口映射到宿主机（生产编排不会）：

| 服务 | 宿主机端口 | 用途 |
| --- | --- | --- |
| `mysql-master` | 3306 | 写库 |
| `mysql-slave` | 3307 | 读库（主从已配好 GTID 自动定位） |
| `es` | 9200 | 搜索 |
| `redis` | 6379 | 缓存 |
| `clickhouse` | 8123（HTTP）/ 9000（TCP） | 日志 |

首次启动要下载镜像并编译 ES（要装 IK 分词插件，约几分钟）。等就绪：

```bash
docker compose ps          # 全部 healthy 才继续
docker compose logs -f es  # ES 最后一个就绪，约 40 秒
```

### 7.2 第二步：注入后端环境变量

```bash
cd <仓库根目录>
cp .envrc.example .envrc
# 编辑 .envrc：把 ****** 换成真实值；本地地址已是 127.0.0.1
direnv allow              # 看到 "direnv: export ..." 才算真正注入
```

没装 direnv，也可以手动加载或直接内联：

```bash
set -a && . ./.envrc && set +a
# 或者：direnv exec . go run ./cmd/server
```

### 7.3 第三步：初始化数据库与索引

```bash
cd backend
go run ./cmd/server -f config/settings.yaml -t run -s init
```

`-t run -s init` 做三件事：建表（`schema.sql`，全部 `CREATE TABLE IF NOT EXISTS`，可重复执行）→ 确保 ES 索引与写入流水线存在 → **继续正常启动**。

注意最后那一步：它不退出，会直接在当前终端把服务跑起来。想先初始化再单独控制服务，就 `Ctrl+C` 停掉，之后用 `go run ./cmd/server` 正常启动；只想初始化、不想启动，用下面两条拆开的命令。

也可以拆开做（排查问题时更有用）：

```bash
go run ./cmd/server -f config/settings.yaml -db          # 只建表
go run ./cmd/server -f config/settings.yaml -es -s ensure # 只建索引/流水线
```

> **策略文本目录**：进程启动时会读仓库根的 `skills/`（捏捏的口吻、投稿机审规则），
> 读不到或格式不合规就**不启动**，错误里会点名具体文件（ADR-0021）。
> 你在 `backend/` 里启动，所以 `.envrc.example` 里给的是 `BLOGX_SKILLS_DIRS='../skills'`——
> 从旧 `.envrc` 升级时补上这一条，否则第一步就会撞上"目录读不到"。
> 改完文案先跑 `node scripts/check-skills.mjs`，它和启动时的校验是同一套规则。

### 7.4 第四步：设置管理员密码

**没有默认账号**。第一次打开后台（`http://localhost:3001/admin/`）会被跳到 `/setup`，
在那里设用户名和密码——这是现在的主路径，不需要记任何命令。

这个入口只在**库里一个管理员都没有**时开放：判断只看角色不看状态（一个被禁用的管理员
也算"已经初始化过"，否则停用账号会让入口重新对所有人开放）。调用时角色被强制写成管理员，
请求体里的 role 一律忽略。

想用命令行建号也可以（适合自动化部署）：

```bash
cd backend
go run ./cmd/server -f config/settings.yaml -t user -s create \
  -user-role admin \
  -user-username admin \
  -user-password 'YourStrongPassword' \
  -user-nickname 站长
```

`-user-role` 接受 `admin` / `user` / `guest`，也接受数字 `1` / `2` / `3`。
不加任何 `-user-*` 参数时进入**交互模式**：逐步问角色、用户名、密码（密码不回显）。

> **别被数字骗了**：后端 `RoleAdmin=1`、`RoleUser=2`、`RoleGuest=3`，而管理后台前端下拉框的显示顺序是「普通用户 / 管理员 / 访客」。
> 这个方向历史上是反的，曾在后台造成"选普通用户、结果设成管理员"的提权事故。现在前端已收口到 `frontend_admin/app/utils/roles.ts` 并有单测钉住数字。**用命令行建号时请用文字角色名，别用数字。**

### 7.5 第五步：启动两个前端

```bash
# 终端 A —— 读者站
cd frontend
corepack pnpm install
corepack pnpm dev            # http://localhost:3000

# 终端 B —— 管理后台
cd frontend_admin
corepack pnpm install
corepack pnpm dev            # http://localhost:3001/admin/
```

### 7.6 访问地址

| 地址 | 是什么 |
| --- | --- |
| http://localhost:3000 | 读者站 |
| http://localhost:3001/admin/ | 管理后台 |
| http://127.0.0.1:8080/health | 后端健康检查 |
| http://127.0.0.1:8080/api/... | API 直连 |
| http://127.0.0.1:9200 | ES（`elastic` / `.envrc` 里的密码） |

注意后台的**尾斜杠**：`/admin` 在 nginx 里是 301 跳到 `/admin/`，本地直连 3001 时也要带 `/admin/`，否则 404。

### 7.7 只想全部跑在 Docker 里？

```bash
cd deploy/compose/production     # 生产编排同样能本地跑
cp env.example .env              # 然后把 BLOGX_NGINX_ENV 改成 local
docker compose up -d --build
# 浏览器打开 http://localhost
```

`BLOGX_NGINX_ENV=local` 时 nginx 不要求证书、只监听 80，两个子站都走容器内 upstream。想省内存就把 `BLOGX_NGINX_ENV` 改成 `api-only`，只留 API。

---

## 八、前后端契约（唯一耦合点）

契约的**唯一来源是后端 Go 代码里的注解**。前端类型全部机器生成，不手写、不跨 app 共享。

```
backend 注解  ──swag v2──►  backend/docs/swagger.json  ──openapi-typescript──►  frontend/app/types/openapi.d.ts（构建期派生，不入库）
                                                       └─────────────────────►  frontend_admin/app/types/openapi.d.ts（构建期派生，不入库）
```

**改了接口只需重新生成并提交 `backend/docs/swagger.json`**（两端 `app/types/openapi.d.ts` 已移出 git 并 `.gitignore`，`pnpm install` 时若契约存在会自动生成，`dev`/`build`/`lint`/`typecheck`/`test` 等脚本都会显式前置强制刷新；也可手动执行 `pnpm openapi:types`）：

```bash
# 生成工具的安装 ref 只在 scripts/tool-versions.env 定义（CI / 本地门禁 / 门禁自检三处消费）
cd backend
. ../scripts/tool-versions.env && go install "$SWAG_MODULE@$SWAG_VERSION"   # 只需一次
make openapi                                              # → docs/swagger.json（唯一入库契约）

# 如需单独刷新本地 IDE 类型（不提交）：
cd ../frontend        && corepack pnpm openapi:types       # → app/types/openapi.d.ts（gitignored）
cd ../frontend_admin  && corepack pnpm openapi:types
```

三个坑，都踩过：

1. **必须用 swag v2**，且命令带 `--v3.1`。v1 只出 Swagger 2.0，而 `openapi-typescript` 只吃 3.x。
2. **`make openapi` 失败时 exit code 可能仍是 0**（例如注解里写了 `map[string]any`，swag 报错后静默跳过写文件）。此时「生成后有没有差异」恰好是空的，用 `git diff --exit-code` 当判据会全绿；验证走仓库级判定 `node scripts/check-contract-freshness.mjs`（临时文件逐字比对 + 条目数量不下降 + 新增结构在场），失败原因区分 `SILENT_SKIP` 与 `COMMAND_FAILED`。
3. 注解引用别的包的类型时，**那个包必须被文件真正 import**——注释不参与编译。代码里没用到就写 `_ "路径"`。

前端侧用 `app/utils/contract.ts` 的三层工具消费契约：`RequiredSchema<K>`（响应必填）、`Nullable<T,K>`（显式可空）、`OptionalFields<T,K>`（后端可能不返回）。**可空性有三种状态**，混了就会出现"构造兜底对象时编译不过"：`T` → `T`；`*T` → `T | null`；`*T` + `omitempty` → 字段整个缺席，必须用 `OptionalFields`。

CI 有两个 job 专门盯这件事：`contract`（`swagger.json` 必须与注解一致，判定与本地门禁 / 门禁自检共用 `scripts/check-contract-freshness.mjs`）和 `contract-types`（共用 `scripts/check-contract-types.mjs` 校验两份 `openapi.d.ts` 未入库/已忽略且可从 `swagger.json` 复现派生出完整 paths/schemas，配合两端 `typecheck` 闭环）。**只做前一半会漏掉"契约无法派生或误将派生类型提交入库"的失效。**

---

## 九、后端命令行参考

```
./server [flags]
```

| 参数 | 取值 | 作用 |
| --- | --- | --- |
| `-f` | 路径，默认 `config/settings.yaml` | 配置文件位置 |
| `-role` | `api` / `river` / `image-ref` / `cron` / `worker` / `all` | 进程角色，默认 `all` |
| `-db` | 无 | 执行建表（幂等），做完就退出 |
| `-es` + `-s` | `init` / `ensure` / `delete` / `article-sync` | ES 索引操作，做完就退出 |
| `-t` + `-s` | `run init` / `user create` | 组合操作 |
| `-t imagegc` | 可选 `-apply` | 孤儿图清单（只读）；带 `-apply` 才真删图片 |
| `-t imagerefgc` | 可选 `-apply` | 孤儿图片引用清单（只读）；带 `-apply` 才删引用行 |
| `-filter-import` | 文件路径 | 初始词表导入（TSV / NDJSON），默认只报告；带 `-filter-import-apply` 才写库 |
| `-filter-coverage` | 无 | 词表覆盖体检：打印总量与七类分布，缺必需类目时告警（只读，不打印词条） |
| `-filter-sweep` | 可选 `-filter-sweep-apply` / `-filter-sweep-reindex` | 存量内容清洗：扫六个文本面替换命中词，默认只报告；`-apply` 才写库 |
| `-version` / `-v` | 无 | 打印版本（**在读取配置之前处理**，缺环境变量也能用） |

### role 的含义

| role | 启动什么 | 什么时候单独用 |
| --- | --- | --- |
| `api` | HTTP 服务 + outbox 中继 | 只扩 API 实例、不动后台任务 |
| `river` | MySQL → ES 同步 + outbox 中继 | 把 CDC 与 API 拆到不同机器 |
| `image-ref` | 图片引用关系监听 | 同上 |
| `cron` | 定时任务（Redis 计数刷盘、日志清理、浏览历史 90 天清理） | 需要单点执行的任务 |
| `worker` | river + image-ref + cron | 后台任务全包 |
| `all` | worker + api（默认） | 单机部署 |

**`cron` 与 `river` 类角色要单实例。** river 靠 `BLOGX_RIVER_SERVER_ID` 区分身份，cron 靠 Redis 锁互斥——多实例同时跑不会写坏数据，但会互相抢锁、白白消耗资源。

### ES 子命令

| 命令 | 作用 | 危险度 |
| --- | --- | --- |
| `-es -s ensure` | 索引/流水线不存在就创建，存在不动 | 安全，可重复 |
| `-es -s init` | **先删后建**索引与流水线 | 会清空索引（重建后靠 river 回填） |
| `-es -s delete` | 删除索引与流水线 | 搜索立即不可用 |
| `-es -s article-sync` | 把 MySQL 里的文章全量刷进 ES | 安全，用于索引被清后回填 |

改了 `article_models` 的字段映射之后的标准动作：

```bash
./server -f config/settings.yaml -es -s init          # 重建索引（新映射）
./server -f config/settings.yaml -es -s article-sync  # 全量回填
```

---

## 十、门禁（提交前必跑）

CI 只在你 push 之后才跑，所以本地有这个脚本。**跑过它，等于本地结论和 CI 一致。**

```bash
bash scripts/check.sh            # 全量：后端 + 两个前端 + 门禁自检
bash scripts/check.sh backend    # 只跑后端
bash scripts/check.sh frontend   # 只跑两个前端
bash scripts/check.sh gates      # 只做门禁自检（证明门禁真的会红）
```

它检查的东西：`go build` / `go vet` / 架构守卫棘轮（两遍，第二遍含 `_test.go`）/ 集成测试（`-tags integration -race`）/ 契约类型是否过期 / 两端 `lint` + `typecheck` + `test` + `coverage` 门槛。

可用环境变量：

| 变量 | 效果 |
| --- | --- |
| `BLOGX_FAST=1` | 跳过 `-race`，快约一倍。**提交前别用** |
| `BLOGX_NO_CACHE=1` | 不复用 Go 测试缓存，强制全量真跑（CI 语义） |
| `BLOGX_SKIP_INTEGRATION=1` | 只跑单元测试，跳过 golden 与容器契约（会打印警告） |
| `BLOGX_MYSQL_ADDR=host:port` | 复用已有 MySQL，省掉每次起临时容器（约 10 秒） |

集成测试需要 Docker（testcontainers 会起 MySQL/ClickHouse）。**Docker 不可用时脚本会跳过并打印醒目警告，不会静默通过**——静默跳过正是门禁撒谎的经典方式，这里专门堵过。

几个已知的本地噪声，不是代码问题：

- `nuxt prepare` 偶发 `EPERM: .nuxt/eslint.config.mjs`（Windows 文件被占用），脚本会自动重试三次。
- 架构棘轮基线在 `scripts/arch-baseline.env`，**当前是 0**，只准降不准升。别在别处写死这个数字。

---

## 十一、部署到服务器

### 11.1 前置条件

| 项 | 建议 |
| --- | --- |
| 系统 | Linux（x86_64），Docker 24+ 与 Compose v2 |
| 内存 | **8 GB 起步，16 GB 更稳**。compose 里各服务 limits 合计约 9.8 GB（那是上限不是占用） |
| 磁盘 | 40 GB+（MySQL 数据 + ES 索引 + ClickHouse 日志 + 上传图片） |
| 端口 | 80 **和** 443，其余一律不开（见下面那条最容易漏的） |
| 域名 | 已解析到服务器 IP，证书已备好 |

> **80 和 443 是两条独立的安全组规则，要分别放行。**
> 云平台（腾讯云 / 阿里云 / 轻量应用服务器各自叫安全组或防火墙）里放行 80 **不等于**放行 443。
> 只放 80 的症状很具体：`http://域名` 正常、`https://域名` 死活打不开，浏览器通常是「连接超时」而不是证书错误。
> 这种情况下服务器侧一切正常（`curl -kI https://127.0.0.1/` 返回 200），**包在到达服务器之前就被丢了**，
> 排查路径见[常见问题](#十四常见问题)里「HTTP 能打开、HTTPS 打不开」。

Linux 上 ES 还需要（否则容器反复重启，日志里是 `max virtual memory areas vm.max_map_count [65530] is too low`）：

```bash
sudo sysctl -w vm.max_map_count=262144
echo 'vm.max_map_count=262144' | sudo tee -a /etc/sysctl.conf
```

### 11.2 nginx 的四种形态

部署形态由**一个变量** `BLOGX_NGINX_ENV` 决定，`render-config.sh` 据此推导域名、证书、upstream 与子站开关：

| 形态 | 域名 | 443 + 证书 | `/` | `/admin/` |
| --- | --- | --- | --- | --- |
| `local` | `localhost` | 否（只监听 80） | 读者站 | 后台 |
| `test` | `blog.gentlybeing.cn` | 是 | 读者站 | 后台 |
| `production` | `blogx.gentlybeing.cn` | 是 | 读者站 | 后台 |
| `api-only` | `blog.gentlybeing.cn` | 是 | 404 | 404 |

要换域名，在 `.env` 里加 `BLOGX_NGINX_SERVER_NAME='你的域名'`（compose 已透传，留空回退默认值）。
改 `render-config.sh` 里的默认值也能生效，但那是仓库文件，`git pull` 会和上游冲突，不推荐。

### 11.3 首次部署

```bash
# 1. 取代码
git clone <repo> /opt/blogx && cd /opt/blogx

# 2. 准备生产环境变量
cd deploy/compose/production
cp env.example .env
vi .env
```

`.env` 里**必须改**的（其余可留示例值）：

```ini
BLOGX_APP_ENV='production'              # 走 https 才写 production（开 Secure Cookie）；http 环境写 dev
BLOGX_GIN_MODE='release'
BLOGX_APP_HOST='0.0.0.0'          # ← 最容易漏，漏了 /api 全 502

BLOGX_NGINX_ENV='production'       # ← 模板默认是 local，必须改

BLOGX_JWT_SECRET='<openssl rand -base64 48>'
BLOGX_JWT_ISSUER='blogx'

BLOGX_DB_PASSWORD='<强密码>'
BLOGX_DB_REPL_PASSWORD='<强密码>'
BLOGX_REDIS_PASSWORD='<强密码>'
BLOGX_ES_PASSWORD='<强密码>'
BLOGX_CLICKHOUSE_PASSWORD='<强密码>'

# 前端（运行期注入，不用重新构建镜像）
BLOGX_WEB_ENV_PROFILE='production'
BLOGX_WEB_SITE_URL='https://你的域名'
BLOGX_WEB_API_UPSTREAM='http://blogx_server:8080'
BLOGX_ADMIN_ENV_PROFILE='production'
BLOGX_ADMIN_SITE_URL='https://你的域名/admin'
BLOGX_ADMIN_WEB_SITE_URL='https://你的域名'
BLOGX_ADMIN_API_UPSTREAM='http://blogx_server:8080'
```

> **那几行 `MYSQL_ROOT_PASSWORD="$BLOGX_DB_PASSWORD"` 已经从这个模板里删掉了。**
> 原因：`.env` **不做变量嵌套展开**（compose 只对 compose 文件里的 `${...}` 插值，不解析 `.env` 内部的值）。
> 那几行要么落成字面量 `"$BLOGX_DB_PASSWORD"`，要么被人改成 `${BLOGX_DB_PASSWORD}` 之后依然不生效，
> 只是看起来配上了。compose 本来就直读 `BLOGX_*`（见 `MYSQL_ROOT_PASSWORD: ${BLOGX_DB_PASSWORD}`），
> 从来没读过这些别名。确实需要 `docker run --env-file` 时，在命令行显式传即可。

```bash
# 3. 放证书（production / test / api-only 三种形态都读这个固定名）
mkdir -p /opt/blogx/deploy/state/nginx/cert
cp your-cert.pem /opt/blogx/deploy/state/nginx/cert/domain.pem
cp your-cert.key /opt/blogx/deploy/state/nginx/cert/domain.key
chmod 600 /opt/blogx/deploy/state/nginx/cert/domain.key

# 4. 启动
docker compose up -d --build
```

> 不想手动准备证书：用 acme.sh 签发并自动续期（续期后自动重载 nginx），命令见[快速开始 · 场景 2](#2-服务器-https-docker-拉起)的 B 方案。

首次启动会自动初始化，不用手动跑迁移。`deploy/docker/api/entrypoint.sh` 会先查 `runtime_config_models` 表：

- **表不存在** → 自动执行建表，等 ES 就绪，再 `-es -s ensure`，然后才真正启动服务；
- **表已存在** → 跳过初始化，直接启动。

这带来一个副作用要知道：**它只认这一张表**。所以 ①想重新初始化，得先把这张表删掉（或手动执行 `-db`），否则 entrypoint 永远认为"已经初始化过了"；②**后来新增的表不会被自举**——只要 `runtime_config_models` 还在，升级时就必须手动执行一次 `-db`（见 [11.4](#114-更新版本)），否则用到新表的接口会报"表不存在"。本项目至今新增过 `article_hot_top_models`（热门置顶）、`project_models`（项目实体），以及拆树 expand 批（#274）逐张指名立项的 `collection_outline_node_models`（合集目录树）与 `project_outline_node_models`（项目目录树）四张表，都走这条路；相关的一次性部署步骤见 [11.4](#114-更新版本)。#277 收缩后旧共用树表 `content_outline_node_models` 已从建表脚本与 testkit 登记中移除，生产库由**部署时手工 DROP**；`-db` 不会替你 DROP 任何表。

**启动要多久**：首次 `up` 含构建，几分钟；之后重启约 **40 秒**，其中大头是 ES 自己的冷启动（entrypoint 的 `wait_for_es` 每 3 秒探一次），应用连上 Redis/MySQL/ES 本身只要几毫秒。`blogx_server` 的探针间隔是 10s，所以"进程就绪"到"被判定 healthy"最多再差 10 秒。

```bash
# 5. 确认状态
docker compose ps                       # 全部 Up (healthy)
docker compose logs -f blogx_server     # 看启动日志

# 6. 创建管理员（同本地步骤）
docker compose exec blogx_server /app/server \
  -f config/settings.yaml -t user -s create \
  -user-role admin -user-username admin -user-password '<强密码>'

# 7. 冒烟测试
curl -sI https://你的域名/health    | head -1
curl -sI https://你的域名/          | head -1
curl -sI https://你的域名/admin/    | head -1
curl -s  https://你的域名/api/site/seo | head -c 200; echo
```

顺带查一下集群状态，正常应是 `green`：

```bash
docker compose exec es sh -c 'curl -s -u elastic:$ELASTIC_PASSWORD \
  "http://127.0.0.1:9200/_cluster/health?pretty"' | head -6
```

单节点也是 `green` 才对：索引定义里用的是 `auto_expand_replicas: "0-1"`（按数据节点数自动取值，1 节点 → 0 副本），所以不会再出现"永远 yellow"。

另外 `entrypoint.sh` 会在 `blogx_server` 里拉起一个 ES 看门狗（`deploy/docker/api/es-watch.sh`），每 60 秒采样一次、**只在状态变化时**写日志，前缀 `[es-watch]`。它记录的正是 `docker compose ps` 看不见的东西——ES 中途挂过、重启过。用法见[常见问题](#十四常见问题)。

`api/site/seo` 那条最有价值：它同时穿过 nginx 反代、Go 服务、MySQL 连接三件事，而前三条任何一条挂了都可能只是缓存或纯前端的问题。

**但上面这四条在服务器上跑，只能证明"nginx 和后端活着"，证明不了"公网能进来"** —— 它们走的是 127.0.0.1，根本不经过安全组。真正的上线判定必须从外部做一次：

- 手机流量（关掉 WiFi）打开 `https://你的域名`，或
- 从任意另一台机器访问，或
- 用外部探测（SSL Labs、`curl` 一台别的服务器）

这一步不过，基本就是安全组没放行 443，跟证书、nginx、后端都无关。

浏览器访问 `https://你的域名`（读者站）与 `https://你的域名/admin/`（后台）。

### 11.4 更新版本

**推荐主路径：CI 预构建推送国内 OCI 仓库，生产机只 `pull` 不编译**（[ADR-0041](docs/adr/0041-ci-prebuilt-production-images-via-oci-registry.md)）。`.github/workflows/publish-images.yml` 会在 `main` 合并时按服务路径过滤自动构建 `linux/amd64` 镜像并推送双标签 **`sha-<7位>`**（不可变回滚）与 **`production`**（滚动消费），也支持在 GitHub Actions 页面通过 `workflow_dispatch` 手动勾选 `build_server` / `build_web` / `build_admin`：

- `blogx-server`：`backend/**`、`skills/**`（`api/Dockerfile` 打包进镜像）、`deploy/docker/api/**`
- `blogx-web`：`frontend/**`、`backend/docs/swagger.json`、`deploy/docker/web/**`
- `blogx-admin`：`frontend_admin/**`、`backend/docs/swagger.json`、`deploy/docker/admin/**`

> **一次性前置配置（GitHub Secrets + 生产机 `docker login`）**
>
> 在 GitHub 仓库 `Settings → Secrets and variables → Actions` 配置以下 4 个 Repository Secrets（代码零硬编码云厂商域名；任一项为空时 workflow 会明确列出缺失名并 `exit 1`，绝不静默跳过）：
>
> | Secret 名称 | 说明 | 腾讯云 TCR 示例（默认） | 阿里云 ACR 一行切换示例 |
> | --- | --- | --- | --- |
> | `BLOGX_REGISTRY_HOST` | OCI 仓库主机名（**不含 `https://` 与路径**） | `ccr.ccs.tencentyun.com` | `registry.cn-<region>.aliyuncs.com` |
> | `BLOGX_REGISTRY_NAMESPACE` | 镜像命名空间 | `<你的命名空间>` | `<你的命名空间>` |
> | `BLOGX_REGISTRY_USERNAME` | OCI 登录用户名 | 控制台访问凭证账号 | 控制台固定/临时账号 |
> | `BLOGX_REGISTRY_PASSWORD` | OCI 登录密码 / 访问令牌 | 控制台访问凭证密码 | 控制台访问密码 |
>
> 生产机首次登录并把 `.env` 中的三个 `BLOGX_*_IMAGE` 指向对应仓库（以腾讯云 TCR 为例；切阿里云 ACR 只需把 `ccr.ccs.tencentyun.com` 换为 `registry.cn-<region>.aliyuncs.com`）：
>
> ```bash
> docker login ccr.ccs.tencentyun.com
> # 若改用阿里云 ACR：docker login registry.cn-hangzhou.aliyuncs.com
> ```
>
> ```ini
> # deploy/compose/production/.env（腾讯云 TCR 默认示例）
> BLOGX_SERVER_IMAGE='ccr.ccs.tencentyun.com/<namespace>/blogx-server:production'
> BLOGX_WEB_IMAGE='ccr.ccs.tencentyun.com/<namespace>/blogx-web:production'
> BLOGX_ADMIN_IMAGE='ccr.ccs.tencentyun.com/<namespace>/blogx-admin:production'
>
> # 一行切换阿里云 ACR（替换主机名即可）：
> # sed -i 's|ccr\.ccs\.tencentyun\.com|registry.cn-hangzhou.aliyuncs.com|g' .env
> ```

#### 标准升级流程（CI 预构建拉取）

```bash
cd /opt/blogx
# 0) 动手前先看机器余量并记录当前镜像 ID/digest（数据库备份见 12.3）
free -h && df -h
git pull                                 # 同步编排文件 / nginx / config 模板

cd deploy/compose/production
docker compose images                    # 记录当前运行版本，便于核对与回滚

# 1) 显式拉取三个应用镜像（避免触碰 es 的 pull_policy: never）
docker compose pull blogx_server blogx_web blogx_admin

# 2) 先 down 再 up -d：不留旧容器，让 nginx 重新解析 upstream IP（不要加 -v）
docker compose down
docker compose up -d
docker compose ps                        # 等全部 Up (healthy)

# 3) 幂等建表与补列（新增表 / ddl.columnAdditions 必须跑，可重复执行；必须用 exec）
docker compose exec blogx_server /app/server -f config/settings.yaml -db

# 4) 部署后就绪验收（确认 /health/ready 且 cdc_river 为 running）
bash ../../../scripts/verify-deploy.sh
```

数据库不需要破坏性迁移步骤。`-db` 执行的是 `schema.sql`（全部 `CREATE TABLE IF NOT EXISTS`）与 `ddl.columnAdditions` 幂等补列，重复跑没有副作用——这也和项目的**零 DDL 硬约束**一致：口径是**只做加法**（允许新增表、允许给既有表补列），**不做改名、改类型、删列**，也不会替你 DROP 任何表。曾经作为零 DDL 唯一登记例外的通用取景表 `picture_crop_models` 已随取景体系退场；**当前没有任何登记例外**，再开例外须另开 ADR。口径出处见 [`docs/architecture/overview.md` §六 A1](docs/architecture/overview.md)。它的物理下线是一次性现场操作，见 [11.4.3](#1143-本批189的一次性部署序列新表取景表下线与索引重建)。

#### 构建一定要先 `down`、再**串行**重建

> **离线兜底**：三份 `deploy/docker/{api,web,admin}/Dockerfile` 与 compose `build:` 块完整保留；**仅当 OCI 镜像仓库不可用或本地离线调试时**退回本机构建。

`docker compose build` 默认**并行**构建所有服务。这台机器（3.6–4 GB）同时跑 Go 构建 + 两个 Nuxt 构建会瞬间吃满内存，后果不是"构建失败"这么温和：

- 内核 OOM 把机器拖进 swap 风暴，`sshd` 连 banner 都发不出来（**SSH 直接失联**），站点同时 502；
- 极端情况整机**重启**，构建前功尽弃（甚至单独构建 `blogx_web` 也曾触发 OOM 重启，需先 `docker compose stop es clickhouse` 并限制 `NODE_OPTIONS=--max-old-space-size=768`）。

离线兜底时的串行发布顺序是：

```bash
cd /opt/blogx/deploy/compose/production
set -a; . ./.env; set +a

docker compose down                                    # 先释放容器占的内存
docker compose build blogx_server                      # 一次只建一个
NODE_OPTIONS=--max-old-space-size=1024 docker compose build blogx_web
NODE_OPTIONS=--max-old-space-size=1024 docker compose build blogx_admin
docker compose up -d
docker compose ps
docker compose exec blogx_server /app/server -f config/settings.yaml -db
bash ../../../scripts/verify-deploy.sh
```

`down` 只是停容器删网络，**卷不动**，数据安全；代价是这段时间站点不可用，属于计划内停机。

#### 构建完必须让容器**重建**，否则跑的还是旧镜像

容器在创建那一刻就固定了镜像 ID，`docker restart` / 宿主机重启 / `docker compose start` 都只会用**原来那个**镜像。镜像 tag 变了不等于容器变了。判断方法是比对两个 ID：

```bash
docker inspect -f '{{.Image}}' blogx-web            # 容器正在用的
docker inspect -f '{{.Id}}'    blogx-web:production # tag 现在指向的
```

不一致就重建：

```bash
docker compose up -d --force-recreate blogx_web blogx_admin blogx_server
```

漏了这一步的症状很像"代码没生效"：容器健康检查报旧 bug、日志里是修复前的堆栈，而镜像明明已经重建过。

#### 重建 `blogx_server` 之后要顺手重启 `nginx`

nginx 在**启动时**解析一次上游主机名（`proxy_pass http://blogx_server:8080`），之后把 IP 记在进程里。
`--force-recreate` 会给容器分配**新的 IP**，而 nginx 没重建，于是它继续往旧 IP 转发：

```
502 Bad Gateway
nginx/1.27.5
```

这时后端本身是好的（`docker logs blogx_server` 里全是 200），只有入口在打空。所以重建后端之后补一条：

```bash
docker compose restart nginx
```

判断口径：`curl -sk https://127.0.0.1/health` 在服务器上返回 200，但外网首页 502 —— 就是这一条。

### 11.4.1 升级到带索引变更的版本：重建 ES + 全量回填

ES 改不了既有字段的映射（ADR-0015 给文章文档加了 `author_is_admin`，删了 `admin_top` / `author_top` / `top`），只能**先删后建索引再回填**。

索引映射是**编译进镜像**的，所以这两条命令必须跑在**新镜像**上——先构建、先重建，最后才切换正在跑的容器：

```bash
cd /opt/blogx/deploy/compose/production

# 1) 构建新镜像但不切换（正在跑的容器还是旧代码，站点不受影响）
docker compose build

# 2) 用新镜像重建索引与写入流水线（先删后建，索引立刻变空）
docker compose run --rm blogx_server /app/server \
  -f config/settings.yaml -es -s init

# 3) 把 MySQL 里的文章全量刷进 ES（回填期间搜索仍是不全的）
docker compose run --rm blogx_server /app/server \
  -f config/settings.yaml -es -s article-sync

# 4) 切换到新镜像
docker compose up -d
```

顺序不能反：先回填再 `init`，回填的内容当场被删掉，搜索会一直空着直到 river 重新追上；用旧镜像 `init` 建的还是旧映射，等于白做。**重建到回填完成之间搜索会短暂返回空结果**，这是预期行为，不是故障；回填完成后 river（`-role=all` 默认带）继续同步增量。

### 11.4.2 升级到带新表 / 新列的版本：手动跑一次 `-db`

entrypoint 只在 `runtime_config_models` 缺失时才跑初始化（见 [11.3](#113-首次部署)），**版本升级时新加的表不会被自举**；同理，给既有表新补的列也不会自己出现——`schema.sql` 里是 `CREATE TABLE IF NOT EXISTS`，对已存在的表是空操作。所以升级后要显式跑一次 `-db`：

```bash
docker compose exec blogx_server /app/server \
  -f config/settings.yaml -db
```

`-db` 现在做两件事，都是幂等、可重复跑的：

1. 建出 `schema.sql` 里登记的全部表；
2. 按 `backend/internal/platform/mysql/ddl/migrate.go` 的 `columnAdditions`，给**既有的表**补齐缺失的列与唯一索引（先查 `information_schema`，再决定是否 `ALTER`）。

它仍然只做加法：不改列名、不改类型、不删列，也不 DROP 任何表。那几类动作会让 CDC（ES 文章投影与 image-ref 两条链路）按列名解析静默错位，必须另开 ADR 且由人工现场执行。

ADR-0015 引入的 `article_hot_top_models`（热门置顶运营位）与 #189 的 `project_models`（项目实体）属于「新表」这一类；手机号登录这一批给 `user_models` 补了 `phone` 列与 `uk_user_phone`，属于「新列」这一类。漏了这一步的症状分两种：新表对应的接口报「表不存在」，或者登录 / 资料接口报 `Unknown column 'phone'`——其它功能照常，很容易被当成"代码没生效"。

一次完整的升级顺序：**重建索引 + 回填 → 部署新代码 → 手动 `-db` → 后台设置三个开关与热门置顶**。本批（#189）另有"物理下线取景表"这一步，完整序列见 [11.4.3](#1143-本批189的一次性部署序列新表取景表下线与索引重建)。

### 11.4.3 本批（#189）的一次性部署序列：新表、取景表下线与索引重建

这一批（#189 合批：项目实体、站点配置瘦身、删除文章索引一致性、封面定形、头像定形、浏览历史、私信重构）横跨契约重生成、新建表、物理删表、CDC 监听变更与索引映射变更，**整体只能整包回滚**。部署按下面的顺序一次走完，每一步都不可省。

> 历史说明：上一轮"轮播表重建 + 通用取景表合并"（#118 / #119）是一次已经执行完的现场操作，步骤不再需要重跑，也不再保留在本文；需要回看时查 git 历史。

**0. 备份（必做，物理删表不可逆）**

```bash
cd /opt/blogx/deploy/compose/production
set -a; . ./.env; set +a
mkdir -p /opt/blogx/backup

# 全库备份
docker compose exec -T mysql-master mysqldump -u"$BLOGX_DB_USER" -p"$BLOGX_DB_PASSWORD" \
  --single-transaction --routines "$BLOGX_DB_NAME" \
  > /opt/blogx/backup/blogx-before-189-$(date +%F-%H%M).sql

# 删表前单独留一份取景表快照（只在第 3 步之前有意义）
docker compose exec -T mysql-master mysqldump -u"$BLOGX_DB_USER" -p"$BLOGX_DB_PASSWORD" \
  --single-transaction "$BLOGX_DB_NAME" picture_crop_models \
  > /opt/blogx/backup/picture-crop-$(date +%F-%H%M).sql
```

**1. 停服务并串行重建三个镜像**

内存受限的机器不能并行构建（见 [11.4 构建约定](#构建一定要先-down再串行重建)）：

```bash
docker compose down
docker compose build blogx_server
docker compose build blogx_web
docker compose build blogx_admin
```

**2. 手动建两张项目表**

容器自举只认 `runtime_config_models`，新表不会被补建（见 [11.3](#113-首次部署)）。用**新镜像**跑一次 `-db`：

```bash
docker compose run --rm blogx_server /app/server \
  -f config/settings.yaml -db
```

产出 `project_models`。`-db` 只做 `CREATE TABLE IF NOT EXISTS`，不会 ALTER 既有表，也不会 DROP 任何表。

（`project_article_models` 与 `collection_article_models` 已在 #225 从 `schema.sql` 里删除：它们不再被登记，也不该再被建出来；生产库里的这两张表由人工 DROP，见 [11.4.4](#1144-本批209-合批目录树的一次性部署序列) 第 3 步。）

**3. 物理下线取景表**

取景体系已全量退场：`schema.sql` 不再登记它，代码也不再读写它。`-db` **不会**替你删表，这里必须手工执行一次（不可逆，确认第 0 步备份已完成）：

```bash
docker compose exec mysql-master mysql -u"$BLOGX_DB_USER" -p"$BLOGX_DB_PASSWORD" "$BLOGX_DB_NAME" \
  -e "DROP TABLE IF EXISTS picture_crop_models;"
```

`banner_crop_models` 若在更早的升级里已经下线，这里不再处理；`picture_crop_models` 删掉之后，旧封面按居中兜底渲染，不迁移、不回填。之后后端不应再有任何代码路径访问它（删除文章 / 删除轮播已不再清取景行）。

**4. 重建索引并全量回填**

本批改了索引映射（软删标记、移除取景字段），删除文章的索引移除也依赖新映射。用新镜像先删后建索引，再全量回填（期间搜索短暂不全是预期）：

```bash
docker compose run --rm blogx_server /app/server \
  -f config/settings.yaml -es -s init
docker compose run --rm blogx_server /app/server \
  -f config/settings.yaml -es -s article-sync
```

**5. 强重建启动**

镜像 tag 变了不等于容器变了（见 [11.4 重建约定](#构建完必须让容器重建否则跑的还是旧镜像)）：

```bash
docker compose up -d --force-recreate blogx_web blogx_admin blogx_server
```

**6. 重启反向代理**

nginx 在启动时缓存上游 IP，`--force-recreate` 会给 `blogx_server` 分配新 IP；不重启 nginx 会 502（见 [11.4 反代约定](#重建-blogx_server-之后要顺手重启-nginx)）：

```bash
docker compose restart nginx
```

**7. 健康检查与冒烟**

```bash
docker compose ps                                   # 全部 Up (healthy)
curl -sk https://127.0.0.1/health | head -1         # 200
curl -sk https://127.0.0.1/       | head -1         # 200
curl -sk https://127.0.0.1/admin/ | head -1         # 200
curl -s  https://你的域名/api/site/seo | head -c 200; echo
```

再从外网（手机流量或另一台机器）打开 `https://你的域名` 一次。冒烟项按这一批的改动逐条过：

- 后台「项目」页可用：新建 / 编辑 / 收录文章 / 排序都能保存；读者站项目列表与详情能打开；
- 私信可收发：HTTP 发送成功后，对方在线时收到通知、刷新能看到消息；断网重连后仍能发出；
- 删除一篇文章后，读者站刷新即搜不到（首页「最新」与搜索结果都不再出现）；
- 备案号显示正确（后台改完刷新读者站页脚即生效）；
- 上传头像后各处头像为正方形；上传封面时能看到 16:9 定形预览，线上构图与预览一致；
- 顶部「创作」入口在右侧、与亮暗切换 / 个人信息同一套样式；发布门控关闭时不出现；
- 确认物理下线：`docker compose exec mysql-master mysql -u"$BLOGX_DB_USER" -p"$BLOGX_DB_PASSWORD" "$BLOGX_DB_NAME" -e "SHOW TABLES LIKE 'picture_crop_models';"` 输出为空；
- `-t imagegc`（先只读）清单里没有因本轮删表新增的孤儿引用；必要时再跑 `-t imagerefgc`。

排错要点：漏了第 2 步 → 后台「项目」页与读者站项目路由报"表不存在"；漏了第 3 步 → 旧表还在（不影响功能，但取景残留在库里）；漏了第 4 步 → 删除文章后读者站仍能搜到（索引里是无标记旧文档）；漏了第 6 步 → 外网 502 而容器 healthy。

### 11.4.4 本批（#209 合批：目录树）的一次性部署序列

本批（#209 合批：合集/项目的目录树、阅读页左栏、后台树编辑器、裁剪窗、上传用途与比例校验、封面兜底、正文渲染主题、编辑入口、私信 WS 白名单；收尾 #225 删旧扁平收录接口）**只新增一张表**、不 ALTER 既有表；#225 另外把两张旧扁平收录中间表从代码里删干净，生产库的两张表由第 3 步人工 DROP。新表不会被 entrypoint 自举，升级时必须手动跑一次 `-db`。

**1. 备份与串行重建三镜像**

同 [11.4.3](#1143-本批189的一次性部署序列新表取景表下线与索引重建) 的第 0–1 步：先备份数据库，再 `down` + 串行构建 `blogx_server` / `blogx_web` / `blogx_admin`。

**2. 手动建新表**

先确认依赖服务在线——`-db` 启动时会 `InitES`，ES 不可达会直接 `fatal` 退出（2026-11-04 部署时踩过）：

```bash
docker compose up -d mysql-master mysql-slave redis es clickhouse
# 等 es / mysql 变成 healthy 后再执行下一步
docker compose ps
```

```bash
docker compose run --rm blogx_server /app/server \
  -f config/settings.yaml -db
```

产出 `content_outline_node_models`（合集与项目共用的目录树表）。`-db` 只做 `CREATE TABLE IF NOT EXISTS`，不会 ALTER 既有表，也不会 DROP 任何表。漏了这一步的症状：后台合集/项目的「目录编排」页与读者站合集/项目详情报"表不存在"，其它功能照常。

**3. 物理下线两张旧扁平收录中间表（#225）**

`schema.sql` 与 testkit 都已不再登记 `collection_article_models` / `project_article_models`，后端也不再有读写它们的代码（旧扁平收录 / 批量收录 / 收录行排序 / 失效清理接口已全部删除，只保留项目之间排序 `PATCH /projects/order`）。`-db` **不会**替你删表，这里必须手工执行一次（不可逆，确认第 1 步备份已完成；上线时这两张表均为 0 行，所以不涉及数据迁移）：

```bash
docker compose exec mysql-master mysql -u"$BLOGX_DB_USER" -p"$BLOGX_DB_PASSWORD" "$BLOGX_DB_NAME" \
  -e "DROP TABLE IF EXISTS collection_article_models, project_article_models;"
```

删完刷新后台「目录编排」与读者站合集/项目详情，一切应照常；收录关系与层次只存在 `content_outline_node_models` 里，所以删表不需要迁移或回填。

**4. 强重建、重启 nginx 与健康检查**

```bash
docker compose up -d --force-recreate blogx_web blogx_admin blogx_server
docker compose restart nginx
docker compose ps
curl -sk https://127.0.0.1/health | head -1
```

**5. 冒烟与已知限制**

目录树、阅读页左栏与「目录」抽屉、编辑入口、封面兜底、裁剪窗、私信「实时已连接」、上传比例校验的逐项验收口径，以及「DNS 已恢复（2026-11-04）、上传闭环与比例校验待部署后复验」等已知限制，以 `docs/adr/` 与 `docs/architecture/` 的现行口径为准。

> 本节记录的是 **#221 当时**的一次性部署序列（产出 `content_outline_node_models`）。两张具名树表取而代之，旧共用表已从建表脚本与 testkit 登记中移除；当前手动 `-db` 与部署时手工 DROP 旧表的顺序以现行目录树 ADR 为准。历史步骤不回头改写。

### 11.4.5 本批（#234 合批：阅读互动、消息中心与历史记录）的一次性部署序列

本批（#234 合批：#235 点赞/收藏真相、#236 右栏互动条、#237 右栏高度、#238 评论区、#239 消息中心、#240 私信并入、#241 历史独立页、#242 裁剪窗、#243 陌生人开关、#244 正文色板、#245 文档收口；收尾 #247）**不改表结构**：没有新表、没有列变更，`-db` 不需要再跑。要动的是**契约与前端**，且三端必须同批上线——本批有破坏性 API 变更：

**1. 备份与串行重建三镜像**

同 [11.4.3](#1143-本批189的一次性部署序列新表取景表下线与索引重建) 的第 0–1 步：先备份数据库，再 `down` + **串行**构建 `blogx_server` / `blogx_web` / `blogx_admin`（内存受限机器不要并行构建）。

**2. 契约已随代码重新生成，不要手工补**

`backend/docs/swagger.json` 与两端 `app/types/openapi.d.ts` 已在本批一起提交。若部署流程里又跑了一次 `make openapi` / `pnpm openapi:types`，跑完先 `git diff` 确认没有把本批之外的内容带进来（契约是生成的单一来源，手改会在下次生成时被覆盖）。

**3. 强重建、重启 nginx 与健康检查**

```bash
docker compose up -d --force-recreate blogx_web blogx_admin blogx_server
docker compose restart nginx
docker compose ps
curl -sk https://127.0.0.1/health | head -1
```

**4. 冒烟与数据策略**

- 逐项验收与已知限制以 `docs/adr/` 相应条目的「当前生效约束」为准。
- 浏览历史保留 **90 天**（软删 + 每日 04:10 cron）：上线后第一次清理在次日凌晨执行，不会立刻删数据；`-role` 不含 `cron` 的进程不会跑它。

### 11.4.6 本批（#269 合批：后台加固与私信风控）的一次性部署序列

本批**新增一张表** `chat_block_models`（私信屏蔽 / 拉黑，[ADR-0018](docs/adr/0018-chat-dual-channel-http-write-ws-notify.md)），既有三张私信表不加列；契约 `swagger.json` 无变化。串行部署，顺序不可省：

**1. 部署代码（后端 → 读者站 → 后台，逐层验证）**

```bash
cd /opt/blogx && git merge --ff-only origin/main
cd deploy/compose/production && set -a && . ./.env && set +a
docker compose up -d --build blogx_server
docker compose up -d --build blogx_web
docker compose up -d --build blogx_admin
docker compose restart nginx
```

**2. 手动建新表（漏了这步，屏蔽 / 拉黑会报表不存在，别的功能照常）**

```bash
docker compose exec blogx_server /app/server -f config/settings.yaml -db
```

`-db` 执行的都是 `CREATE TABLE IF NOT EXISTS`，可重复跑；不要改成运行时 `AutoMigrate`（见 [11.4.2](#1142-升级到带新表的版本手动建一次表)）。

**3. 冒烟**

- 文章页「私信」→ 进入 `/messages/chat` 并选中该作者（不再是"接入中"toast）。
- 后台「站点 → 私信」看到并可保存「发送间隔（秒）」「每日上限（条）」两个新字段；改完立刻生效，**不用重启**。
- 30 分钟并账 tick 会重算私信未读（与文章计数同一个 tick），可在下一次 tick 后核对徽标与会话内数字一致。
- 图片私信：通过「发送图片」上传一张（走七牛回调 → `image_models`），外链图片被拒。
- 普通用户拿自己的 token 放进 `blogx_admin_access_token` 时被踢回后台登录页；管理员登录正常。

### 11.5 回滚

三个镜像地址与 tag 由 `.env` 中的变量控制（`env.example` 已提供默认值与 TCR/ACR 示例）。

**推荐（CI 预构建镜像 · 按不可变 `sha-<7位>` 精确回滚）**：每次 `.github/workflows/publish-images.yml` 构建成功都会推送不可变标签 `sha-<7位>`（对应 `main` 提交短哈希）。回滚时把 `.env` 中出问题的服务改为目标 `sha-<7位>` 标签（ACR 替换主机名为 `registry.cn-<region>.aliyuncs.com`）：

```ini
# deploy/compose/production/.env（腾讯云 TCR 示例；可只回滚单个服务）
BLOGX_SERVER_IMAGE='ccr.ccs.tencentyun.com/<namespace>/blogx-server:sha-<7位>'
BLOGX_WEB_IMAGE='ccr.ccs.tencentyun.com/<namespace>/blogx-web:sha-<7位>'
BLOGX_ADMIN_IMAGE='ccr.ccs.tencentyun.com/<namespace>/blogx-admin:sha-<7位>'
```

```bash
cd /opt/blogx/deploy/compose/production
docker compose pull blogx_server blogx_web blogx_admin
docker compose down                       # 不要加 -v
docker compose up -d                      # 注意：严禁带 --build
docker compose ps
bash ../../../scripts/verify-deploy.sh
```

**为什么严禁带 `--build`**：compose 里这几个服务同时保留了 `build:`（离线兜底）和 `image:`，带 `--build` 会触发本机重构建并把 tag 覆盖回新代码——等于把"回滚"变成"又发布了一次"，还可能把 3.6G 生产机打到 OOM。

**离线本机构建兜底回滚**：若当时走的是本机串行构建（未推 OCI 仓库），发布前需先打日期 tag 留档，出事时把 `.env` 改回该本地 tag 再 `docker compose down && docker compose up -d`（同样不带 `--build`）：

```bash
docker tag blogx-server:production blogx-server:2026-10-26
docker tag blogx-web:production    blogx-web:2026-10-26
docker tag blogx-admin:production  blogx-admin:2026-10-26
```

### 11.6 上线检查清单

- [ ] `BLOGX_APP_HOST=0.0.0.0`、`BLOGX_NGINX_ENV=production`、`BLOGX_GIN_MODE=release`
- [ ] 五个密码全部换成强密码，`BLOGX_JWT_SECRET` 已重新生成
- [ ] 证书放在 `deploy/state/nginx/cert/domain.pem` / `domain.key`，私钥权限 600
- [ ] 安全组/防火墙**分别**放行了 80 与 443；`docker compose ps` 里 mysql/redis/es/clickhouse **没有**宿主机端口映射
- [ ] `curl https://域名/health` 返回 200（服务器上跑，只证明进程活着）
- [ ] **从外网访问一次 `https://域名` 成功**（手机流量 / 另一台机器）。服务器上 curl 127.0.0.1 永远通，它不过安全组，证明不了公网可达
- [ ] ES 集群 `"status": "green"`（单节点靠 `auto_expand_replicas: "0-1"`，不该是 yellow）
- [ ] `/` 与 `/admin/` 都能打开，后台能登录（已用命令行建号）
- [ ] 上传一张图片，确认返回七牛 CDN 域名且能打开。**没配七牛时这一项会报「站点未启用图片上传」，属预期**
- [ ] 发一篇文章，等几秒后在站内搜索能搜到（验证 river 链路）
- [ ] 后台日志页有数据（验证 ClickHouse 链路）
- [ ] 备份任务已配置（见 [12.3](#123-备份与恢复)）
- [ ] 「站点配置 → 内容过滤」页顶部没有红色「缺少必需类目」提示
- [ ] **词表覆盖体检通过**：`/app/server -f config/settings.yaml -filter-coverage` 打印「必需类目均非空（politics, violence）」（见 [12.2.3](#1223-内容过滤词表的生成导入与体检)）。涉政 / 暴恐两类只进数据库、不进仓库，漏导入不会让任何 CI 变红

---

## 十二、运维手册

### 12.1 端口与容器

| 容器 | 生产是否暴露 | 说明 |
| --- | --- | --- |
| `nginx` | **80 / 443** | 唯一入口 |
| `blogx-server` | 否 | Go API，`/health` 供健康检查 |
| `blogx-web` | 否 | 读者站 Nitro，3000 |
| `blogx-admin` | 否 | 后台 Nitro，3001 |
| `mysql-master` / `mysql-slave` | 否 | 3306 |
| `redis` | 否 | 6379 |
| `es` | 否 | 9200 |
| `clickhouse` | 否 | 9000 / 8123 |

需要临时连进去排查时，用 `docker compose exec` 而不是改 compose 加端口——改端口意味着把数据库暴露到公网。

`nginx` 那行的 80 / 443 是**容器侧**的映射，宿主机外面还有一层云平台的安全组/防火墙，两边都要放开才算通。只开 80 的典型表现见[常见问题](#十四常见问题)「HTTP 能打开、HTTPS 打不开」。

### 12.2 常见运维命令

```bash
cd /opt/blogx/deploy/compose/production
set -a; . ./.env; set +a     # 让下面的 $BLOGX_* 可用（不 source 就是空值）

docker compose ps                          # 状态
docker compose logs -f --tail=200 blogx_server
docker compose restart blogx_server        # 重启单个服务
docker compose up -d --build blogx_server  # 只重建后端

# 看应用日志（按日期分目录，路径相对本目录）
ls ../../state/api/logs/

# 查 ES 索引文档数（走容器内，不用把 9200 暴露到公网）
docker compose exec es curl -s -u "elastic:$BLOGX_ES_PASSWORD" \
  'http://127.0.0.1:9200/article_index/_count?pretty'

# 集群状态：正常应是 green；yellow 说明有副本分不出去（见常见问题）
docker compose exec es sh -c 'curl -s -u elastic:$ELASTIC_PASSWORD \
  "http://127.0.0.1:9200/_cluster/health?pretty"' | head -6

# 索引是不是"正规建出来的"：数一下 IK 分词器出现次数，0 = 裸索引（搜索会不准）
docker compose exec es sh -c 'curl -s -u elastic:$ELASTIC_PASSWORD \
  "http://127.0.0.1:9200/article_index/_mapping"' | grep -c ik_max_word

# ES 有没有挂过 / 重启过（由容器内的看门狗记录，只在状态变化时写）
# 用 -F 按纯字符串匹配：方括号和反斜杠都不用转义，复制粘贴不会走样
docker compose logs blogx_server | grep -F 'es-watch'

# 查表行数
docker compose exec mysql-master mysql -u"$BLOGX_DB_USER" -p"$BLOGX_DB_PASSWORD" \
  "$BLOGX_DB_NAME" -e "SELECT COUNT(*) FROM article_models"
```

### 12.2.1 点赞关系对账（一次性，`-t reconcile -s digg`）

**背景**：修复前「取消点赞」走软删，行留在 `article_digg_models` 里、占着唯一键
`uk_article_digg (article_id, user_id)`（该索引不含 `deleted_at`），于是
「点赞 → 取消 → 再点赞」必然撞键。

**修复之后残行不再阻断再次点赞**——`Add` 会把软删行恢复成活行。所以下面的对账
**不是必须跑的修复步骤**，而是用来：看清线上到底积了多少残行、按需回收磁盘。

```bash
cd /opt/blogx/deploy/compose/production
set -a; . ./.env; set +a

# ① 只读统计：看清楚再动（默认就是这个模式，不删任何东西）
docker compose exec blogx_server /app/server -f config/settings.yaml \
  -t reconcile -s digg

# ② 确认无误后加 -apply，物理删掉软删残行（活行一条不动）
docker compose exec blogx_server /app/server -f config/settings.yaml \
  -t reconcile -s digg -apply
```

输出含义：

| 字段 | 含义 |
| --- | --- |
| `活关系行` | 用户当前真实点着的赞 |
| `软删残行` | 历史取消点赞留下的痕迹，占着唯一键但读不到 |
| `孤儿行(文章已删)` | 指向已软删文章的残行。**只统计、不自动清理** |
| `本次物理删除` | 仅 `-apply` 时非 0 |

三条执行约定：

1. **先备份再 `-apply`**。删除不可逆，按 [12.3 备份与恢复](#123-备份与恢复) 做一次全量备份。
2. **孤儿行不自动删**。文章软删是可恢复操作，误删点赞关系等于"用户恢复文章后点赞全没了"。这类行交给删文章的级联清理处理。
3. **可以重复跑**。`-apply` 之后残行为 0，再跑一次是 no-op。

等价的只读 SQL（不想跑二进制时用这个）：

```sql
SELECT COUNT(*) AS 活关系 FROM article_digg_models WHERE deleted_at IS NULL;
SELECT COUNT(*) AS 软删残行 FROM article_digg_models WHERE deleted_at IS NOT NULL;
```

### 12.2.2 孤儿图清单与真删（`-t imagegc`）

**背景**：图片是浏览器直传存储、后端只签发任务，**没有任何"这张图还有没有人用"
的回收机制**。引用账本（`image_ref_models`）由 image-ref 从 binlog 维护，但一直
**只写不读**——这条命令是第一个按 `image_id` 反查它的代码。默认**只出清单**，
带上 `-apply` 且运行时开关 `image_gc.enabled=true` 才会真删（issue #139 / #140）。

```bash
cd /opt/blogx/deploy/compose/production
set -a; . ./.env; set +a

# 只读清单 + 二次确认预演：图片行、引用账本、存储对象都不会被改动
docker compose exec blogx_server /app/server -f config/settings.yaml -t imagegc

# 真删：重扫真实引用做二次确认后，先删存储对象、成功才清账本并硬删行
docker compose exec blogx_server /app/server -f config/settings.yaml -t imagegc -apply
```

输出含义：

| 字段 | 含义 |
| --- | --- |
| `冷静期` | 只选中上传早于「现在 - N 天」的图。N 是运行时配置 `image_gc.grace_days`，默认 14 |
| `候选` | 真实引用数为 0、过了冷静期、非头像、非审核中/封禁的图；每条列出 id / 对象键 / 上传时间 / 状态 / **账本引用数** / **真实引用数** |
| `账本不一致` | 账本 0 条但真实引用 >0：账本漏记的证据（CDC 死信，或换过存储域名/前缀）。**供人工复核，不是候选** |
| `剩余` | 超过单次上限（`image_gc.batch_limit`，默认 50、硬上限 500）没检查/没处理的条数 |
| `计划删除` / `删除成功` | 通过二次确认的条数 / 真正删掉的条数（预演时前者非零、后者恒为 0） |
| `指向已删除文章的引用行` | 只统计、不自动删：文章可能从回收站恢复，图不能先没了 |

四条执行约定：

1. **默认只读**。不带 `-apply` 只做清单与二次确认预演；图片行、引用账本、存储对象都不动。
2. **二次确认不信任账本**：真删前重扫四类引用源（文章正文/封面、轮播封面、收藏封面、
   用户头像），并重读账本头像与"已删除文章引用"；任一不通过整条跳过并记录原因。
3. **删除顺序只有一套**：复用 `Service.Remove`（先删存储对象，确认成功才用
   `DeleteWithRefs` 清账本并硬删行）。对象删失败时本地行保留，下次重试幂等。
4. **能关、可调**：`image_gc` 是运行时配置段，开关/冷静期/上限每次执行现读，改配置不必重启。
   后台还没有编辑入口之前，可改库里 `runtime_config_models` 的
   `name='image_gc'` 那行 JSON（如 `{"enabled":true,"grace_days":7,"batch_limit":50}`）。
   `enabled` 默认 false，异常时改成 false 即可立刻停手。

日志里也会留一条结论：清单是 `孤儿图清单扫描完成: ... 检查=N 选中=N 排除=N 剩余=N`；
真删是 `孤儿图回收完成: ... 选中=N 删除成功=N 跳过=N(原因=条数) 剩余=N`。

日志目录映射（都在 `deploy/state/` 下，已在 `.gitignore` 内）：

| 宿主机路径 | 容器内 | 内容 |
| --- | --- | --- |
| `state/api/logs/` | `/app/logs` | 应用日志，按日期分目录 + `wal/` 兜底 |
| `state/api/uploads/` | `/app/uploads` | 静态路由目录。**当前代码没有写入方**（历史遗留），图片实际存七牛 |
| `state/api/var/` | `/app/var` | river 位点等运行时状态 |
| `state/mysql/*/data` | `/var/lib/mysql` | 数据库文件 |
| `state/es/data` | ES 数据目录 | 索引 |
| `state/clickhouse/data` | CH 数据目录 | 日志表 |
| `state/nginx/logs/` | `/var/log/nginx` | 访问/错误日志 |

**`state/api/var` 不要随便删。** river 的 binlog 位点存在这里，删了会从头重扫，轻则重复同步、重则把旧数据覆盖回去。

### 12.2.3 内容过滤：词表的生成、导入与体检

内容过滤（ADR-0032）把「命中词替换成 `*`」放在落库之前，所以词表本身是**运行时配置**：
线上一共有哪些词，只能看库，不能看仓库。

词表分两段来源，这是最容易出错的地方：

| 类目 | 从哪来 | 为什么 |
| --- | --- | --- |
| 毒品 / 赌博 / 诈骗 / 色情 / 假证发票 | 仓库里的生成脚本默认产出 | 词条不敏感，可以进 git 与 CI |
| **涉政 / 暴恐** | **只在部署机生成、直接导入数据库** | 词表一旦进 git 历史就等于永久公开（`git log` 无法遗忘），所以 ADR-0032 决策 8 要求这两类**不进仓库、不进默认配置、不进 CI 日志** |

后果是：**仓库全绿、CI 全绿、后台页面显示三万条，仍然可能这两类是空的。**
2026-11-22 生产就是这样——`politics` 0 条、`violence` 0 条，而当时六个文本面对涉政内容完全不拦，
没有任何环节报错。下面三步里的第 3 步（体检）就是为了让这种情况没法再静默通过。

```bash
# ── 在**有 node 的机器**上做（开发机即可）────────────────────────────────
# 生产镜像里没有 node（Go 运行时镜像），所以生成这一步不在服务器上跑。
#
# 0) （一次性）暴恐类的分类触发词写在本地私有文件里，每行一词；文件放 .gotmp/（已 gitignore）。
#    不配也能导入，但枪爆刀各类会兜底归到「诈骗」，后台按类目筛就看不见它们。
mkdir -p .gotmp && $EDITOR .gotmp/violence-hints.txt

# 1) 生成词表：--include-all 才会带上涉政与暴恐两类。
#    默认**不截断**（limit 0）：实测 6 万条时引擎构建 0.7s、进程 RSS 135MB，
#    而截断会按 Unicode 排序砍词、砍掉主干留下变体，制造"写变体才命中"的漏洞。
#    需要小词表时才显式给 --limit <n>（按类目比例截断）。
#    产物落 .gotmp/（gitignored）：绝不提交、绝不贴进 issue / 日志。
BLOGX_VIOLENCE_HINTS=.gotmp/violence-hints.txt \
  node scripts/content-filter/build-wordlist.mjs --include-all --out .gotmp/words.tsv

# 2) 整份传上去（默认就是把整个词库导进去）。导入是幂等的：库里已有的词会算进
#    「跳过已有」，一个词都不会重复；想先看差异就先只跑第 4 步的 dry-run。
scp .gotmp/words.tsv ubuntu@<服务器>:/tmp/words.tsv && ssh ubuntu@<服务器> chmod 600 /tmp/words.tsv

# ── 在部署机上做 ─────────────────────────────────────────────────────
cd /opt/blogx/deploy/compose/production

# 3) 拷进容器（容器里读这个文件；跑完就删）
docker compose cp /tmp/words.tsv blogx_server:/tmp/words.tsv

# 4) 导入：先 dry-run 看清「会新增多少条」，再写库
#    幂等：重跑不产生重复词；**同词保留库里已有的档位与类目**（不覆盖人工改过的分类）
docker compose exec blogx_server /app/server -f config/settings.yaml -filter-import /tmp/words.tsv
docker compose exec blogx_server /app/server -f config/settings.yaml -filter-import /tmp/words.tsv -filter-import-apply

# 5) 重启让引擎按新词表重建（导入是写库，跑着的进程仍在用启动时那份词表）
docker compose restart blogx_server

# 6) 体检：只读（不写库、不补默认行），打印总量 + 七类分布；缺必需类目时给 ⚠ 与下一步动作。
#    输出只有类目名与条数，不打印任何词条（词表是敏感数据）。
docker compose exec blogx_server /app/server -f config/settings.yaml -filter-coverage

# 7) 清理：容器与宿主机上的词表文件都删掉
docker compose exec blogx_server rm -f /tmp/words.tsv && rm -f /tmp/words.tsv
```

**第 6 步的输出必须看到「必需类目均非空（politics, violence）」**才算导入完成 ——
必需类目只有这两类（`contentfilter.RequiredCategories`），其余五类缺了通常会反映在
导入报告里，不单列为红灯。同一份体检也会在服务启动与后台保存词表时写进日志
（缺类目时是 `Warn` 级）；后台「站点配置 → 内容过滤」页顶部另有红条，红条判定用的是
后端下发的 `missing_required_categories`，与日志同一份判据。

> 一个已知的类目偏差：如果你之前没配 `violence-hints.txt`，枪爆刀那批词在库里一直是
> `fraud` 类。导入时**同词不会改分类**（这是有意的，避免覆盖人工调整），所以这批词会
> 留在「诈骗」下——仍然拦截，只是后台按类目筛时看不到它们。`violence` 只收新增的那部分。

词表变了之后，历史内容不会自动改写。这一步**必须先预演、由人判断**，而不是照着跑一遍：

```bash
# 8) 存量清洗预演（dry-run 默认，什么都不写）：扫六个文本面（文章标题/摘要/正文、
#    评论、昵称、简介、私信、合集），报告每个面的命中条数 / 替换处数，最后一行是
#    「类目归因」—— 告诉你这些命中来自哪一类。第 11 段为空时这条命令会直接报错，
#    而不是打印一份「0 命中、看起来很干净」的报告。
docker compose exec blogx_server /app/server -f config/settings.yaml -filter-sweep

# 9) 只有预演结果被人确认才可以 apply（会把历史文本替换成等长 *，不可逆）：
#    docker compose exec blogx_server /app/server -f config/settings.yaml -filter-sweep -filter-sweep-apply
#    2026-11-22 这次上线就**没有** apply：预演显示 272 处命中里 176 处来自涉政宽泛词
#    （技术文章里出现"政府""政策"这类语境很正常），先收窄词表再谈清洗。

# 10) 重建 ES 索引：MySQL 里已经是替换后的文本了，但 ES 里还是旧文档。
#     两条命令等价，二选一（带 -filter-sweep-reindex 会在第 9 步末尾自动做）。
docker compose exec blogx_server /app/server -f config/settings.yaml -es -s init
docker compose exec blogx_server /app/server -f config/settings.yaml -es -s article-sync
```

验收口径（按你做到哪一步看对应几条）：

- 导入那一步：`-filter-coverage` 打印「必需类目均非空（politics, violence）」；
- 清洗那一步：预演的「类目归因」里没有你无法接受的大头（否则先收窄词表或加白名单）；
- apply 之后：「关键词风险」后台页能看到记录，重复跑第 8 步应报告 0 命中（幂等），
  用旧词搜索不到历史内容（前提是第 10 步重建过索引）。

### 12.2.4 主干补全：把「只有变体、没有主干」的缺口补上

词表里大量条目是「主干 + 渠道/交易后缀」的组合（`冰毒`、`冰毒qq`、`qq出售冰毒`）。
引擎是子串匹配，所以只要**主干本身**在表里，变体在不在都无所谓；反过来，如果某条主干
**只以变体形式存在**，就会留下覆盖漏洞：

- 表里有 `仿真气枪出售`、`仿真气枪批发`，却没有 `仿真气枪`；
- 文章里单独写 `仿真气枪` 不命中，写成 `仿真气枪出售` 反而命中。

2026-11-22 生产实测：33873 条词表里有 3676 个这类缺口，其中 1009 个是 2–4 字的短主干
（`雷管`、`k粉`、`仿真气枪` 本身就已经是完整词）。

这些裸词**上游词库里其实有**，只是躺在另一份「黑名单」文件（`sensitive_word_dict.txt`，
64419 条）里、没有类目标签；而生成脚本早年按"无标签就丢弃"整批扔掉了那两万条。
现在生成期改成**有类目证据就收**（命中毒品 / 假证发票 / 暴恐等触发词），无证据的长句垃圾
才丢 —— 所以重新生成一次词表，这类裸词会自然进来，不必依赖下面的推导工具。

```bash
# 在有 node 的机器上：从当前词表（库里导出的 / 刚生成的那份）推导缺失主干
node scripts/content-filter/covering-stems.mjs --in cur.tsv --out stems.tsv --dry-run  # 先看数量
node scripts/content-filter/covering-stems.mjs --in cur.tsv --out stems.tsv
# 输出与前面几个导入文件同格式，直接 -filter-import
```

规则（都写在脚本注释里）：候选必须含中文、2–8 个字、自身不带渠道词；**两字全中文**
（`雷管`）有一条变体即可，其余要求两处证据；推导出的主干沿用其变体里出现最多的档位与类目；
前缀与后缀方向都会剥（`出售雷管` 与 `冰毒qq` 都要能推出主干）。

**只补高信号类目，不要批量补 `fraud` 主干。** 这是实测结论：从当时库里的词表推导出的
`fraud` 主干（813 条）导入后，存量清洗预演从 184 处跳到 **1665 处**（其中 `fraud` 1485 处）
—— 这类短词太宽泛，会把正常文章打成星号。同样的做法只补 `drugs` / `violence` /
`fake_docs`，命中数一处没涨，而 `雷管`、`仿真气枪`、`k粉` 都进了表。

（同一批主干若从**上游生成的那份**词表推导，枪爆词会带上正确的 `violence` 类目；
从库里那份推导时，早年按兜底归到 `fraud` 的枪爆词会继续算 `fraud`。）

**白名单分两层，改之前先选对那一层。** 后台「站点配置 → 内容过滤 → 白名单」里是两张表：

| 表 | 效果 | 什么时候用 |
| --- | --- | --- |
| **短语白名单** | 只豁免这一个说法；词本身的其它用法照旧打星 | 正常词里恰好含敏感词：`安全套接层`（SSL）、`现代开发`、`fork 炸弹`、`瑞士军刀` |
| **词级白名单** | 整个词都不再打星（命中仍记录） | 正常用法远多于违规用法的词：`独立`、`证书`、`验证码`、`国家`、`中央` |

两层在引擎里是同一张表（都按"区间覆盖"豁免，见 `contentfilter.MergeWhitelist`），分开只是为了让人
分得清意图：**短语豁免是"只放过这种说法"，整词豁免是"放弃这个词的拦截力"**。配错层的后果很具体：
把 `炸弹` 放进词级白名单，"制作炸弹"就再也不打星了 —— 换成短语白名单里的 `fork 炸弹`，
术语那一处照样放过，真写"炸弹"照旧打星。短语条目只覆盖**已知的连续写法**：出现新变体
（例如 `安全套接字层`）要另加一条；长短语还会连带豁免其中出现的其它敏感词，所以别拿整句话当短语。

**词表规模别只看条数。** 引擎是子串匹配（AC），命中「冰毒」就等于命中「qq出售冰毒」，
所以「主干 + 出售/批发/QQ/电话」这类组合词对覆盖几乎没有增量（生产实测 3 万条里
有 42% 是这种组合）。真正要盯的是**主干是否在表里**（见上一节）以及**必需类目是否为空**。

**扩大词表后，别急着 `-filter-sweep-apply`。** 先跑预演并看报告的最后一节：

```
合计           扫描 235 条 / 命中 80 条 / 替换 209 处
类目归因:     politics 72 条 / fake_docs 12 条 / porn 4 条 / ...
```

「类目归因」这一行的口径是**命中实体条数**：一条内容被同一类目打中只算一次。它和上面的
「替换 N 处」不是同一个数（处数是引擎算的区间并集，跨词重叠只算一次），不要拿它们对账 ——
它只回答一个问题："这些命中来自哪一类"。同样 200 处，来自涉政宽泛词意味着大面积误伤
（技术文章里出现"政府""政策"这类语境很正常），来自毒品垃圾词则说明确实有垃圾内容。
**误伤判断只能靠人**，工具的职责是把"来自哪一类"摆在你面前，而不是替你下结论。

确认可以接受之后，再按第 9 步 apply → 重建 ES。

**词表上到 6 万条以后，后台「内容过滤」页要过 gzip 这一关。** 那一段是整表下发：
6 万条约 4.1MB JSON，未压缩就是 4.1MB 走公网 —— 2026-11-22 线上就是因此在
15s 超时后报「内容过滤配置加载失败」（服务端日志里是正常的 200/27ms，所以不像后端坏了）。
两层保障现在是：

- **nginx 压 JSON**：`deploy/docker/nginx/nginx.conf.tmpl` 的 `gzip_types` 必须含
  `application/json`，并且 `gzip_proxied any`（本栈每个响应都是反代响应）。改完
  `docker compose up -d --force-recreate nginx` 才生效。实测同一响应 4.1MB → 0.40MB。
  `scripts/deploy-config` 有源码级断言守着这两行，别在精简 `gzip_types` 时把它删掉。
- **页面只渲染一窗**：词云默认渲染 600 个，底部给「再显示 N 个」；搜索与类目收窄时窗口归位。
  6 万个 `<button>` 一次塞进 DOM 会卡死浏览器，这一步和超时无关，纯前端规模问题。

请求超时也放宽到 120s（`CONTENT_FILTER_TIMEOUT_MS`）：这是慢链路上的兜底，不是性能目标。
**真正的解法是服务端分页**（词表单列一个分页接口、保存改成逐条/增量），还没做 —— 见
[ADR-0032](./docs/adr/0032-content-filter.md)「补丁五」里记的待办。

### 12.3 备份与恢复

必须备份的只有两样：MySQL、`state/api/var`（river 位点）。`uploads/` 目录当前没有写入方（图片在七牛），除非你手工往里放过文件，否则不用备份。ES 与 ClickHouse 都是**可重建的派生数据**（ES 靠 `article-sync` 回填，日志库丢了就是丢历史日志）。

```bash
cd /opt/blogx/deploy/compose/production
set -a; . ./.env; set +a

# 备份 MySQL
docker compose exec -T mysql-master \
  mysqldump -u"$BLOGX_DB_USER" -p"$BLOGX_DB_PASSWORD" --single-transaction --routines "$BLOGX_DB_NAME" \
  | gzip > /backup/blogx-$(date +%F).sql.gz

# 备份文件与位点
tar czf /backup/blogx-state-$(date +%F).tar.gz \
  ../../state/api/uploads ../../state/api/var
```

恢复时顺序很重要：**先恢复 MySQL，再恢复 `var/`，最后才启动 blogx_server**。反了的话 river 会以一个未来位点启动，增量数据永远补不回来。

### 12.4 日志去哪看

三个地方，用途不同：

1. **标准输出**：`docker compose logs`，受 compose 的 `json-file` 10 MB × 5 限制，只适合看眼前。
2. **ClickHouse**（`blogx_logs` 库）：结构化日志，后台日志页查的就是它。写入失败会先落 `logs/wal`，恢复后自动重放。
3. **本地文件** `state/api/logs/<date>/`：按天分目录，默认保留 7 天（`BLOGX_LOG_RETENTION_DAYS`），每天 03:30 清理。

"日志被悄悄提前删掉"很难事后发现，所以**生产环境建议把这三个值显式写进 `.env`**，别依赖 `settings.yaml` 的默认值：

```ini
BLOGX_LOG_CLEANUP_ENABLED='true'
BLOGX_LOG_RETENTION_DAYS='7'
BLOGX_LOG_CLEANUP_RUN_AT='03:30:00'
```

---

## 十三、代码约定（改代码前请读）

这几条不是风格偏好，是有守卫脚本兜底的硬约束。违反了门禁会红，或者更糟——**不红但线上出错**。

1. **零 DDL。** 口径是**只做加法**：允许新增表（`CREATE TABLE IF NOT EXISTS` 登记）、允许给既有表**补列**（必须登记在 `backend/internal/platform/mysql/ddl/migrate.go` 的 `columnAdditions`，由 `-db` 幂等执行）；**改名、改类型、删列一律禁止**。经 ADR 立项的登记例外必须一条 ADR 指名，**当前没有任何登记例外**（通用取景表曾是首个也是唯一一个，已随取景退场物理下线；口径出处见 [`docs/architecture/overview.md` §六 A1](docs/architecture/overview.md)）。**CDC 按列名解析**（ES 文章投影与 image-ref 两条链路），改列名会让同步静默错位。
2. **ID 语义字段必须用 `ctype.ID`**，禁止裸整型。守卫规则 R12 兜底，基线 0。
3. **不要拿 ID 比大小。** `ctype.ID` 底层是字符串，`"10" < "9"` 成立。要比较先 `.Uint64()`。
4. **不要用 `ID(123)` 构造 ID**，用 `NewID`。`go vet` 的 `stringintconv` 只抓这一种写法。
5. **单文件 ≤ 800 行**，两端 eslint `max-lines` 强制。
6. **HTTP 层零 SQL**，后台 handler 不得直接查库。
7. **子包可以依赖父包，父包不能依赖子包**（archcheck R10/R11 盯这个）。
8. 一个业务拆出的多个文件收进子包，别平铺。

注释用中文写。标识符、类型名用英文。

---

## 十四、常见问题

**启动就 panic，说缺环境变量**
说明 `.envrc` / `.env` 没生效。`direnv allow` 之后要看到 `direnv: export ...` 才算注入。只是想知道版本号：`./server -version`（它在读配置之前就返回了）。

**所有 `/api` 请求 502，但容器全是 healthy**
九成是 `BLOGX_APP_HOST` 还是 `127.0.0.1`。容器内必须监听 `0.0.0.0`，否则 nginx 连不上。

**MySQL 从库报 1777，主从起不来**
`my.cnf` 被挂载成 777，MySQL 会**忽略所有用户可写的配置文件**（只打一行警告），于是 `gtid_mode=ON` 静默失效。compose 里已经用 entrypoint 先复制再 `chmod 644` 规避了（Windows 上 Docker Desktop 必踩）。如果你改了自己的挂载方式，这个坑会回来。

**ES 容器反复重启**
先看日志判定是哪一类，三种现象完全不同：

- `AccessDeniedException ... /usr/share/elasticsearch/data/nodes` —— 宿主机上数据目录的属主不是 uid 1000。
  compose 的 `es` 服务已经设了 `TAKE_FILE_OWNERSHIP: 'true'`，官方 entrypoint 会在启动前
  `chown -R 1000:0` 修掉，**正常不该再出现**；真出现了说明这一步本身失败（宿主机挂载只读、NFS
  `root_squash`、磁盘满），`docker compose logs es | head -5` 能看到那一行报错。注意这个变量是按
  「非空」判定的，写 `'false'` 也照样触发，想关掉只能删掉整行。
- `max virtual memory areas vm.max_map_count [...] is too low` —— Linux 上内核参数太小，见 [11.1](#111-前置条件)。
- OOM / `Killed` —— 内存上限小于 512 MB。`ES_JAVA_OPTS` 已经是 `-Xms512m -Xmx512m`，上限再小就会 OOM。

**怎么知道 ES 中途挂过 / 重启过**
`docker compose ps` 看不出来：`restart: always` 会把它自己拉回来，重启完照样 healthy。
`entrypoint.sh` 会在 `blogx_server` 里拉起一个看门狗（`deploy/docker/api/es-watch.sh`），
每 60 秒采一次 `_cluster/health` 和 JVM uptime，**只在状态变化时**写一行，前缀 `[es-watch]`：

```bash
docker compose logs blogx_server | grep -F 'es-watch'
```

会看到 `检测到 ES 重启：JVM uptime ... -> ...`、`集群状态变化 green -> yellow`、
`ES 不可达` 这类行。uptime 倒退是唯一可靠的“重启过”信号——即使重启正好发生在两次采样之间也能发现。
它只记录、不干预；要主动通知得另接外部监控。

**HTTP 能打开、HTTPS 打不开**
最典型的原因是**云平台只放行了 80、没放行 443**，不是证书也不是 nginx 的问题。按这个顺序定位，三步就能定性：

```bash
# ① 服务器上直连 443：通，说明 nginx + 证书 + 端口映射全都是对的
curl -sI https://127.0.0.1/ | head -1
curl -I --resolve 你的域名:443:127.0.0.1 https://你的域名/    # 不加 -k，顺便验证证书与域名匹配

# ② 抓包看外部请求的 SYN 到底有没有到网卡（跑起来后用浏览器访问一次）
sudo timeout 40 tcpdump -ni any 'tcp port 443 and tcp[tcpflags] & tcp-syn != 0'

# ③ nginx 有没有收到握手痕迹
docker compose exec nginx tail -20 /var/log/nginx/error.log
```

**②③ 都是空的时候（`0 packets captured`、error.log 没有新内容）= 包在到达服务器之前就被丢了**，那只可能是安全组/防火墙。去控制台放行 `TCP:443`，几秒生效，不用重启任何服务。

两个容易把自己带进坑里的点：

- **别用本机的 `Test-NetConnection` / `curl` 判断公网可达性**。开着 Clash 之类的代理（TUN 模式 + fake-ip）时，域名会解析成 `198.18.x.x`，你测到的是本机代理的监听口，返回 `TcpTestSucceeded: True` 也说明不了任何事。要么用手机流量（关 WiFi），要么在服务器上抓包。
- 浏览器报错要分清：`连接超时` = 包被丢（防火墙）；`ERR_SSL_PROTOCOL_ERROR` / 证书告警 = 通了但握手或证书有问题（先确认访问的不是 `www.` 前缀，证书 SAN 里可能只有裸域名）。

**集群一直是 yellow / `unassigned_shards` 大于 0**
单节点集群里索引默认 1 副本，那份副本永远分配不出去，状态就卡在 yellow。项目里的索引定义用的是 `auto_expand_replicas: "0-1"`（1 个数据节点 → 0 副本 → green；多节点 → 1 副本 → 有冗余），所以**新建的索引不会再 yellow**。

已存在的索引要单独改，不重建、不丢数据：

```bash
docker compose exec es sh -c 'curl -XPUT -u elastic:$ELASTIC_PASSWORD \
  -H "Content-Type: application/json" \
  "http://127.0.0.1:9200/article_index/_settings" \
  -d "{\"index\":{\"auto_expand_replicas\":\"0-1\"}}"'
```

yellow 本身不影响读写，但它会让"颜色"这个最直观的信号失效——将来真出问题（主分片丢失是 red、副本缺失是 yellow）时你分辨不出来。别把它当常态放着。

**搜索搜不到文章，但数据库里明明有**
按顺序查：`BLOGX_RIVER_ENABLED` 是否为 `true` → river 日志有没有报 binlog 权限 → 索引是否存在 → 手动回填一次（`-es -s article-sync`）。注意写库后在 ES 里能搜到**有几秒延迟是正常的**。

还有一种更隐蔽的可能：**索引被删过，ES 自己建了个裸索引补上**。判断方法：

```bash
docker compose exec es sh -c 'curl -s -u elastic:$ELASTIC_PASSWORD \
  "http://127.0.0.1:9200/article_index/_mapping"' | grep -c ik_max_word
```

返回 `0` 就是裸索引——没有 IK 分词器（中文按单字切）、没有 `index.default_pipeline`、字段类型是动态推断的。表现是"能搜到但搜不准"或者干脆搜不到，而 `/health` 照样 200、容器照样 healthy。

之所以会这样：`-es -s ensure` 只在**首次初始化那天**跑过一次（`entrypoint.sh` 用 `runtime_site_config_models` 表是否存在判断），之后启动都不再建索引，服务运行期也没有任何索引存在性检查。这时要手工修：

```bash
docker compose exec blogx_server /app/server -f /app/config/settings.yaml -es -s delete   # 删掉裸索引
docker compose exec blogx_server /app/server -f /app/config/settings.yaml -es -s ensure   # 按 mapping 重建
docker compose exec blogx_server /app/server -f /app/config/settings.yaml -es -s article-sync   # 全量回填
```

`delete` 是破坏性的，只删 ES 里的索引，**不动 MySQL 数据**，所以 `article-sync` 能原样灌回来。

**后台登录报 401 / 打开 `/admin/` 是 404**
401：账号没建——第一次打开后台会自动跳到 `/setup` 设密码；想用命令行就 `-t user -s create`。404：少了尾斜杠，或者 `BLOGX_ADMIN_BASE_URL` 与 nginx 的 `location /admin/` 对不上。

**上传图片报「站点未启用图片上传」**
不是 bug，是没配七牛。图片上传只有七牛这一条落地路径（后台「站点 → 对象存储」页：开关 + AK/SK + bucket + 访问域名），
**没有"存本地"的兜底**——`/uploads` 只是静态路由，代码里没有任何写入它的逻辑。要用文章配图就先去七牛建空间。
从建空间到验证连通的完整步骤（含证书自动上传与续期）见[第十六章](#十六七牛云接入与证书自动化)。

**图片上传成功但页面显示不出来**
先看接口返回的 URL 是不是 CDN 域名（后台「对象存储」里的访问域名，**要带协议头**：`https://` 或 `http://`；缺了会直接让上传任务失败，而不是显示问题）。浏览器侧只经 nginx 的
`/uploads/` 与后端静态路由走本地文件，CDN 图片是直连的，跟容器无关——所以"容器里看不到图"是正常的。
前端还有 `BLOGX_WEB_ASSET_PROXY_BASE`（默认 `/uploads`）这个前缀，改错会让所有本地图片 404。
直链 **401** 是空间私有读；HTTPS 页面加载 HTTP 图片会被当 mixed content 拦掉——两类都见[16.7 常见故障对照](#167-常见故障对照)。

**`pnpm install` 之后一堆模块找不到（Windows）**
用了系统级 pnpm。`corepack prepare pnpm@10.33.0 --activate`，然后用 `corepack pnpm ...`。系统 12.x 在 Windows 上不建符号链接。

**本地门禁报 `EPERM: .nuxt/eslint.config.mjs`**
文件被其他进程短暂占用（杀软/索引/编辑器），不是代码问题。脚本会自动重试三次，还不行就单独重跑一次。

**`make openapi` 说成功，但 `swagger.json` 没变化**
swag 遇到不支持的注解（典型是 `map[string]any`）会报错然后**静默跳过写文件，exit code 仍是 0**。此时「生成后有没有差异」恰好是空的，所以 `git diff --exit-code` 判不出这种假绿。跑 `node scripts/check-contract-freshness.mjs`：它生成到临时目录逐字比对，并以 `SILENT_SKIP` 报出这种失效（与 `COMMAND_FAILED` 分开）。注解里请用具名类型。

**`nuxi typecheck` 在 Windows 上 OOM**
加 `NODE_OPTIONS=--max-old-space-size=8192`。`scripts/check.sh` 已经默认设了。

**端口 3306 / 9200 / 6379 被占**
本地编排会把基础设施端口映射到宿主机（生产编排不映射）。本机已经装了 MySQL/Redis，或者同时起了另一套 compose，就会撞车。改 `deploy/compose/local/.env` 里的 `BLOGX_DB_MASTER_PORT` / `BLOGX_DB_REPLICA_PORT` / `BLOGX_ES_PORT` / `BLOGX_REDIS_PORT` 即可，后端那边对应的 `BLOGX_*_HOST` / `_PORT` 也要跟着改。

---

## 十五、需要时可查的文件

README 只能回答"怎么用"。更细的东西都在代码库里，而且它们是**现行事实**——改了代码它们跟着变，不会过期：

| 想知道 | 看哪里 |
| --- | --- |
| 全部环境变量、默认值、哪些必须改 | `deploy/compose/production/env.example`（带注释的完整清单） |
| 后端每个配置项什么意思 | `backend/config/settings.yaml`（逐字段中文注释） |
| 备案号 / 登录开关的默认值 | `backend/config/site_default_settings.yaml` |
| 为什么某些配置在后台改、某些必须在环境变量里 | `docs/architecture/configuration.md` |
| AI 用哪家模型、怎么再加一个供应商 | `docs/architecture/ai-integration.md` |
| 表结构 | `backend/internal/platform/mysql/ddl/schema.sql` |
| 接口清单与出入参结构 | `backend/docs/swagger.json`，或前端 `app/types/openapi.d.ts` |
| nginx 的路由与反代规则 | `deploy/docker/nginx/nginx.conf.tmpl`；变量推导在 `render-config.sh` |
| 容器启动前做了什么（初始化、等 ES、拉起看门狗） | `deploy/docker/api/entrypoint.sh` |
| ES 状态变化的判定逻辑（uptime 倒退 = 重启过） | `deploy/docker/api/es-watch.sh` 顶部注释 |
| ES 索引的 mapping 与那两条"改错不报错"的约定 | `backend/internal/platform/es/articlesync/mapping/article_mapping.json` + `rows.go` 里的 embed 注释 |
| 容器编排、依赖顺序、资源上限 | `deploy/compose/production/docker-compose.yml` |
| 门禁到底检查了什么 | `scripts/check.sh` 顶部注释（每个检查项都写了为什么） |
| 架构守卫规则与当前基线 | `backend/tools/archcheck/`、`scripts/arch-baseline.env` |
| CI 有哪些 job、各自拦什么 | `.github/workflows/ci.yml` |

改代码前最该看的一处不是文档，是 `schema.sql` 和 `archcheck` 的规则——前者告诉你哪些字段不能动，后者告诉你哪些写法会被门禁拦下。

---

## 十六、七牛云接入与证书自动化

图片上传**只有七牛一条落地路径**：`/uploads` 只是静态路由，代码里没有任何写入它的逻辑。所以"配好七牛"不是可选项，而是用文章配图的前提。这一章分两块：**16.1–16.3 接入平台**，**16.4–16.7 证书自动上传与自动续期**（七牛只给 API，不给续期，链路要自己编排）。

### 16.1 七牛控制台侧（一次做完）

| 步骤 | 做什么 | 容易错的地方 |
| --- | --- | --- |
| 建空间 | 对象存储 → 新建空间，记下空间名与**区域** | 区域要对应平台里的「存储区域」；错区上传会失败（`z2` = 华南） |
| 访问控制 | 空间设**公开读**（或自己给直链加签名） | 平台返回的图片直链是**未签名 URL**；私有空间 → 浏览器 401 |
| 密钥 | 个人中心 → 密钥管理 → AK / SK | SK 只填在后台，别写进仓库 |
| 绑定加速域名 | 域名管理 → 添加域名（如 `image.example.com`）→ 复制 CNAME → 去 DNS 服务商加 CNAME 记录 → 回七牛点「验证」 | 只加解析不点验证 = 域名不生效；国内加速要求域名已备案 |
| 协议 | 先只绑 HTTP 也能用，但**平台回调必须是 HTTPS** | 后台「访问域名」的协议头必须与七牛实际支持的协议一致，见 16.2 / 16.4 |

七牛的 CDN 配置改动一般 **5–10 分钟**生效，别改完立刻判死。

### 16.2 平台侧（后台「站点 → 对象存储」）

| 字段 | 填什么 |
| --- | --- |
| 启用七牛云存储 | 开 |
| AccessKey / SecretKey | 七牛 AK / SK。SK 保存后显示 `******`，**留 `******` = 不修改** |
| Bucket | 空间名（如 `myblogx`） |
| **访问域名** | 写 `https://image.example.com`（推荐）。后端会把裸域名 / `http://` / `//` 统一收敛成 `https://`（见 `qiniu.go` 的 `mediaBase`）；但**已经入库的旧 `http://` URL 不会自己变**，要按 16.7 单独批量修正。另外 CDN 域名必须真的配了 HTTPS 证书 |
| 存储区域 | 与空间区域一致 |
| 对象 key 前缀 | 默认 `myblogx`。image-ref 靠它从图片 URL 反解 object key，**改了已有图片的引用关系就对不上** |
| 单图上限 / 凭证有效期 | 默认 5MB / 1800s。有效期是**上传凭证**的寿命，慢网大图容易过期（七牛回 401） |
| 上传回调地址 | `https://<主域名>/api/images/qiniu/callback`。**必须 HTTPS 且证书覆盖该主机名**；**留空 = 不启用回调**，任务永远不会被确认（一直 pending，前端最后报"上传确认超时"） |

保存即热生效（运行时配置现读，不用重启）。

### 16.3 验收到什么程度算接通

1. 后台上传一张图（媒体库或轮播图）。
2. 服务器上看回调有没有到：
   ```bash
   grep 'qiniu/callback' /opt/blogx/deploy/state/nginx/logs/access.log | tail -3
   ```
   应出现**七牛节点 IP** 的 `POST /api/images/qiniu/callback`，状态 200。
3. 数据库应该有行（图片记录 + 任务 ready）：
   ```bash
   docker exec mysql-master mysql -uroot -p"$MYSQL_ROOT_PASSWORD" -N \
     -e "select count(*) from blogx.image_models; select count(*) from blogx.banner_models"
   ```
4. 拿返回的图片 URL 测直链：
   ```bash
   curl -sS -o /dev/null -w '%{http_code}\n' "https://image.example.com/<key>"
   ```
   200 才对；401 = 空间私有（回 16.1 改访问控制）。
5. 后台是 HTTPS、图片域名还是 HTTP 时，图片会被浏览器拦掉——**那是预览被拦，不是上传失败**。彻底解决走 16.4 给图片域名绑 HTTPS。

> **浏览器对 HTTPS 页面里的 HTTP 图片会"自动升级"成 HTTPS 再加载（Chrome / Firefox / Safari 都这样），这个行为没有开关，服务端也关不掉。** 所以只能让图片本身是 HTTPS；改配置、加 CSP 之类都没法"关闭"它。

### 16.4 先弄清两件事

- **七牛只有"上传 / 绑定"的 API，没有"续期"**。证书就是一段 PEM，续期要自己用 ACME 签发再推上去。
- **图片域名走不了 HTTP-01**：它 CNAME 到七牛 CDN，ACME 的验证文件落不到我们服务器 → 必须 **DNS-01**（去 DNS 服务商加 TXT 记录）。而主站 DNS 在火山引擎，所以要一个火山引擎 DNS 插件。

链路：

```
acme.sh（每天 cron，证书 <30 天自动续）
  └ DNS-01：调火山引擎 API 加/删 TXT 记录
      └ 续期成功 → --reloadcmd 触发 qiniu-cert-sync.sh
          ├ POST fusion.qiniuapi.com/sslcert          （QBox 鉴权）→ 拿 certID
          ├ PUT  api.qiniu.com/domain/<域名>/sslize   （Qiniu 鉴权）→ 绑定新证书
          └ 校验 https 可用；旧证书确认解绑后再删
```

> ⚠️ **两套证书别混**：主站 nginx 用 `deploy/state/nginx/cert/domain.pem`（裸域 + www，certbot 签发，见第十一/十二章），七牛 CDN 域名用的是**另一张**、只对这个 CDN 域名生效。主站证书**不能**拿去给七牛用（SAN 里没有 `image.*`）。

### 16.5 签发（acme.sh + 火山引擎 DNS 插件）

```bash
curl https://get.acme.sh | sh -s email=you@example.com
source ~/.bashrc

# 火山引擎没有内置 DNS 插件，用社区脚本
curl -sSfL https://raw.githubusercontent.com/mitkimi/acmesh_volcengine_api/main/dns_volcengine.sh \
  > ~/.acme.sh/dnsapi/dns_volcengine.sh
chmod +x ~/.acme.sh/dnsapi/dns_volcengine.sh

# 火山引擎「访问控制 → API 访问密钥」拿 AK/SK；首次签发后 acme.sh 会加密存进 account.conf
export VOLCENGINE_ACCESS_KEY_ID='<AK>'
export VOLCENGINE_SECRET_ACCESS_KEY='<SK>'

acme.sh --issue --dns dns_volcengine -d image.example.com --keylength 2048
```

### 16.6 推送到七牛（scripts/qiniu-cert-sync.sh）

两个 API 用**两套鉴权**，别混：

| API | 域名 | 鉴权头 | 签名串 |
| --- | --- | --- | --- |
| 证书管理（上传 / 列表 / 删除） | `fusion.qiniuapi.com` | `QBox <AK>:<tok>` | `<路径+query>\n` |
| 域名配置（`sslize` 绑证书） | `api.qiniu.com` | `Qiniu <AK>:<tok>` + `X-Qiniu-Date` | `METHOD 路径+query\nHost\nContent-Type\nX-Qiniu-Date\n\nBody` |

脚本在仓库里：`scripts/qiniu-cert-sync.sh`。它从环境变量读凭据（**不进 git**），依次调上表两个接口，最后 `curl -sSI` 校验一次：

| 变量 | 作用 |
| --- | --- |
| `QINIU_AK` / `QINIU_SK` | 七牛密钥 |
| `CDN_DOMAIN` | 要绑证书的 CDN 域名 |
| `KEY_FILE` / `CHAIN_FILE` | acme.sh 落盘的私钥 / 证书链路径 |
| `CERT_NAME` | 可选，七牛控制台里的证书名（默认用 `CDN_DOMAIN`） |

手动重跑一次：`set -a; . /etc/blogx/qiniu/env; bash /opt/blogx/scripts/qiniu-cert-sync.sh`。

挂到 acme.sh，让每次续期后自动推：

```bash
mkdir -p /etc/blogx/qiniu
cat > /etc/blogx/qiniu/env <<'EOF'
QINIU_AK=<AK>
QINIU_SK=<SK>
CDN_DOMAIN=image.example.com
CERT_NAME=image.example.com
KEY_FILE=/etc/blogx/qiniu/image.key
CHAIN_FILE=/etc/blogx/qiniu/image.pem
EOF
chmod 600 /etc/blogx/qiniu/env

acme.sh --install-cert -d image.example.com \
  --key-file       /etc/blogx/qiniu/image.key \
  --fullchain-file /etc/blogx/qiniu/image.pem \
  --reloadcmd      'set -a; . /etc/blogx/qiniu/env; bash /opt/blogx/scripts/qiniu-cert-sync.sh'
```

`acme.sh` 安装时已往 crontab 写了 `acme.sh --cron`，每晚检查、剩 <30 天才续期，续完自动执行 `--reloadcmd`。全程无人值守（首次签发要人在场点一次）。

不想自建也可以：控制台手动上传证书（一年一次）、或用社区工具 [CertBuddy](https://github.com/Jyonn/CertBuddy)（腾讯云申请 + 七牛部署）。

### 16.7 常见故障对照

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| 浏览器报 **HTTP 579** | 七牛回调业务服务器失败（TLS 证书不匹配 / 域名不可达 / 回调路径 4xx-5xx） | 先自测回调：`curl -sS -o /dev/null -w '%{http_code}\n' -X POST https://<回调域名>/api/images/qiniu/callback -d '{}'`，能回 200 且 body 是业务码就说明网络与 TLS 通了 |
| `unsupported protocol scheme ""` | 旧版本：访问域名缺协议头，后端直接把它拼进 URL | 当前版本已把裸域名 / `http://` / `//` 统一收敛成 `https://`（`qiniu.go` 的 `mediaBase`），不会再出这个错；还出现说明跑的是旧镜像 |
| 上传后任务一直 pending / 前端报确认超时 | `callback_url` 空或不可达 | 看 nginx 有没有七牛的回调 POST；没有就是回调地址/证书问题 |
| 图片直链 **401** | 空间是私有的，直链没签名 | 空间改公开读，或给直链加签名（平台目前没做签名） |
| 图片 URL 能打开但页面不显示 | HTTPS 页面加载 HTTP 图片（mixed content），或前端 `BLOGX_WEB_ASSET_PROXY_BASE` 配错 | 给 CDN 域名绑 HTTPS 并把「访问域名」改 `https://`。浏览器的 HTTP→HTTPS **自动升级无法关闭**，所以不能保留 http 直链 |
| 上传七牛返回 401 / 631 | 401 = 上传凭证无效或过期（有效期 < 上传耗时）；631 = 空间不存在（bucket 名或区域错） | 凭证有效期别低于 60s；bucket 名与「存储区域」和七牛空间对齐 |
| `sslize` 回 500235 / 400302 | 域名未绑证书 / 域名未开 HTTPS | 顺序必须是**先上传证书拿 certID，再 sslize** |
| 证书传上去但 https 不生效 | CDN 配置 5–10 分钟生效 | 等 10 分钟再验；`curl -sSI https://<CDN域名>/` 看证书 SAN |
