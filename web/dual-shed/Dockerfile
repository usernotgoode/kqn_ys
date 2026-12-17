FROM node:22-bookworm-slim AS build
WORKDIR /app
COPY package.json package-lock.json ./
COPY vendor ./vendor
RUN npm ci
COPY . .
RUN UI_COPY_WEB_ONLY=1 npm run build

FROM nginx:stable-alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY security-headers.conf /etc/nginx/security-headers.conf
COPY --from=build /app/dist /usr/share/nginx/html
ARG APP_VERSION=0.1.32
LABEL org.opencontainers.image.version="${APP_VERSION}" cn.ihmeng.update.protocol="2" cn.ihmeng.product="dual-shed-curing-screen"
EXPOSE 80
