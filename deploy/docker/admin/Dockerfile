# syntax=docker/dockerfile:1.7

# frontend_admin 为自洽应用：构建只依赖自身 package.json / pnpm-lock.yaml，不再使用 workspace。
# 构建上下文为仓库根目录（与 api Dockerfile 保持一致）。
FROM node:22-alpine AS builder

WORKDIR /build/frontend_admin

# 层序约束（勿调换）：
#   1) 先只 COPY 依赖清单并 pnpm install —— 依赖层，源码与 swagger.json 改动不会击穿它；
#   2) 再 COPY 全量源码、COPY swagger.json 并执行 pnpm openapi:types 派生类型，最后 build。
# 若把 COPY ./（全量源码）或 swagger.json 挪到 install 之前，每次改动都会重装全部依赖。
ARG NPM_REGISTRY=https://registry.npmmirror.com
ENV COREPACK_NPM_REGISTRY=${NPM_REGISTRY}
ENV npm_config_registry=${NPM_REGISTRY}
ENV PNPM_HOME=/pnpm
ENV PATH=${PNPM_HOME}:${PATH}

RUN corepack enable && corepack prepare pnpm@10.33.0 --activate

COPY frontend_admin/package.json frontend_admin/pnpm-lock.yaml ./

RUN --mount=type=cache,id=pnpm-store,target=/pnpm/store \
    pnpm install --frozen-lockfile --store-dir=/pnpm/store

COPY frontend_admin ./
COPY backend/docs/swagger.json /build/backend/docs/swagger.json
RUN pnpm openapi:types

RUN pnpm exec nuxt build

FROM node:22-alpine AS runner

WORKDIR /app

ENV NODE_ENV=production
ENV NITRO_HOST=0.0.0.0
ENV NITRO_PORT=3001

COPY --from=builder /build/frontend_admin/.output ./.output

EXPOSE 3001

CMD ["node", ".output/server/index.mjs"]
