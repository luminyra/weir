# The console as an nginx image. WEIR_SERVER names the weir it calls;
# unset, it calls its own origin. WEIR_WARD is the origin of the ward that
# signs members in, if one does. Build from this directory:
#
#	docker build -t weir-console .
#	docker run -p 8081:80 -e WEIR_SERVER=https://weir.example.com weir-console
FROM node:24-alpine AS build
WORKDIR /src
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY patches ./patches
RUN pnpm install --frozen-lockfile
COPY . .
RUN pnpm build

FROM nginx:1.29-alpine
COPY deploy/nginx.conf.template /etc/nginx/templates/default.conf.template
COPY deploy/config.sh /docker-entrypoint.d/40-weir-config.sh
COPY --from=build /src/dist /usr/share/nginx/html
ENV WEIR_SERVER="" WEIR_WARD=""
