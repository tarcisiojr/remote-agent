# Interface web: arquivos estáticos e repasse de /api ao control plane.
FROM node:22-alpine AS build
WORKDIR /src
RUN npm install -g pnpm@12.30.1
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web ./
RUN pnpm build

FROM nginxinc/nginx-unprivileged:1.29-alpine
COPY deploy/images/web.nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /src/dist /usr/share/nginx/html
