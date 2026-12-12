# syntax=docker/dockerfile:1
# 上下文是仓库根；Node 在构建平台生成前端，Go 校验并内嵌产物，运行镜像无需 Node。
FROM --platform=$BUILDPLATFORM node:24.22.1-alpine3.23@sha256:0468540aa58203ff9e40c2aab3907c52644ab818af6176b1c70a026137dc92a2 AS web
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
COPY backend/internal/app/testdata/api-samples/ /src/backend/internal/app/testdata/api-samples/
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.25.10-alpine3.22@sha256:26b4d7113039cd51356bd7930ecafd1031d2975dc3b6940ec8ed09457e17cf95 AS build
ARG TARGETOS
ARG TARGETARCH
ARG ROOMUSIC_VERSION=""
ARG ROOMUSIC_COMMIT=""
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY --from=web /src/backend/cmd/roomusic/web/dist cmd/roomusic/web/dist
# 发布流水线可传入 AcoustID 应用密钥与 Fanart.tv 项目密钥。secret 内容不参与构建缓存键，本地更换密钥时使用 --no-cache。
RUN --mount=type=secret,id=acoustid_client --mount=type=secret,id=fanarttv_project --mount=type=secret,id=lastfm_api_key --mount=type=secret,id=lastfm_shared_secret \
    acoustid_ldflags= \
 && if [ -s /run/secrets/acoustid_client ]; then \
        key=$(tr -d '[:space:]' < /run/secrets/acoustid_client); \
        case "$key" in *[!A-Za-z0-9]*) echo 'AcoustID 应用密钥只能包含字母和数字' >&2; exit 1;; esac; \
        acoustid_ldflags=" -X github.com/qlqq/roomusic/backend/internal/sources/acoustid.bundledClientKey=${key}"; \
    fi \
 && fanarttv_ldflags= \
 && if [ -s /run/secrets/fanarttv_project ]; then \
        key=$(tr -d '[:space:]' < /run/secrets/fanarttv_project); \
        case "$key" in *[!A-Za-z0-9]*) echo 'Fanart.tv 项目密钥只能包含字母和数字' >&2; exit 1;; esac; \
        fanarttv_ldflags=" -X github.com/qlqq/roomusic/backend/internal/sources/fanarttv.bundledProjectKey=${key}"; \
    else echo '警告：没有内置 Fanart.tv 项目密钥，可在外部源设置中填写' >&2; \
    fi \
 && lastfm_ldflags= \
 && if [ -s /run/secrets/lastfm_api_key ] && [ -s /run/secrets/lastfm_shared_secret ]; then \
        api=$(tr -d '[:space:]' < /run/secrets/lastfm_api_key); \
        shared=$(tr -d '[:space:]' < /run/secrets/lastfm_shared_secret); \
        case "$api$shared" in *[!A-Za-z0-9]*) echo 'Last.fm 应用密钥格式错误' >&2; exit 1;; esac; \
        lastfm_ldflags=" -X github.com/qlqq/roomusic/backend/internal/scrobbling.bundledAPIKey=$api -X github.com/qlqq/roomusic/backend/internal/scrobbling.bundledSharedSecret=$shared"; \
    else echo '警告：未内置 Last.fm 应用密钥，管理员可自行配置' >&2; \
    fi \
 && test -f cmd/roomusic/web/dist/index.html \
 && go test ./cmd/roomusic/ -run TestEmbeddedAssetsAreContentHashed \
 && CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags="-s -w -X github.com/qlqq/roomusic/backend/internal/platform/buildinfo.version=${ROOMUSIC_VERSION} -X github.com/qlqq/roomusic/backend/internal/platform/buildinfo.commit=${ROOMUSIC_COMMIT}${acoustid_ldflags}${fanarttv_ldflags}${lastfm_ldflags}" \
    -o /out/roomusic ./cmd/roomusic

FROM alpine:3.23@sha256:f3d55900449227ae9e237ede521e7b665d53a253b42065ba90b9db9275e198ad AS caps
RUN apk add --no-cache libcap-utils
COPY --from=build /out/roomusic /app/roomusic
RUN setcap cap_net_bind_service=+p /app/roomusic

FROM mwader/static-ffmpeg@sha256:11a44711684c0b9f754c047dcd64235b8b52deab251bd0e0a86f22faa160749c AS ffmpeg

# 上游 x86_64 包是静态构建；arm64 包链接 glibc 2.28 以上（libc、libm、libstdc++、libgcc，FFmpeg 已静态链入），
# gcompat 缺 fcntl64 等符号，跑不起来。arm64 上带一份 Debian 的 glibc 运行库放进 /opt/fpcalc/lib，
# 由包装脚本经它的加载器启动 fpcalc，不进入 Alpine 的系统库路径。
FROM debian:12-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e AS glibc
ARG TARGETARCH
RUN mkdir -p /out/lib \
 && if [ "$TARGETARCH" = arm64 ]; then \
      for f in ld-linux-aarch64.so.1 libc.so.6 libm.so.6 libstdc++.so.6 libgcc_s.so.1; do \
        cp -L "/usr/lib/aarch64-linux-gnu/$f" /out/lib/; \
      done; \
    fi

FROM alpine:3.23@sha256:f3d55900449227ae9e237ede521e7b665d53a253b42065ba90b9db9275e198ad AS fpcalc
ARG TARGETARCH
ADD --checksum=sha256:c968ad4a0821592a79b158fb2e1f46cbe0a22a0a1dbc0743c67d68e75d15d2bb https://github.com/acoustid/chromaprint/releases/download/v1.6.2/chromaprint-fpcalc-1.6.2-linux-x86_64.tar.gz /amd64.tar.gz
ADD --checksum=sha256:3aa1498126ed272d805bc9d081c77965c9e1e1a0891bb112c13b56ef2ad47bad https://github.com/acoustid/chromaprint/releases/download/v1.6.2/chromaprint-fpcalc-1.6.2-linux-arm64.tar.gz /arm64.tar.gz
COPY --from=glibc /out/lib /glibc
RUN mkdir -p /out/usr/local/bin \
 && if [ "$TARGETARCH" = arm64 ]; then \
      mkdir -p /out/opt/fpcalc \
      && tar -xzf /arm64.tar.gz -C /out/opt/fpcalc --strip-components=1 \
      && cp -a /glibc /out/opt/fpcalc/lib \
      && printf '#!/bin/sh\nexec /opt/fpcalc/lib/ld-linux-aarch64.so.1 --library-path /opt/fpcalc/lib /opt/fpcalc/fpcalc "$@"\n' > /out/usr/local/bin/fpcalc \
      && chmod 0755 /out/usr/local/bin/fpcalc \
      && cp -a /out/opt/fpcalc /opt/fpcalc; \
    else \
      tar -xzf /amd64.tar.gz -C /out/usr/local/bin --strip-components=1; \
    fi \
 && /out/usr/local/bin/fpcalc -version | grep -q '^fpcalc version 1\.6\.2 ('

# 只下载目标架构的 ONNX Runtime 发布包。
FROM scratch AS ort-amd64
ADD --checksum=sha256:bb169b7e374731730d2ae406fb39de7be4b315f413a9132efe896261c31bb503 https://github.com/microsoft/onnxruntime/releases/download/v1.32.0/onnxruntime-linux-x64-1.32.0.tgz /ort.tgz

FROM scratch AS ort-arm64
ADD --checksum=sha256:81a46251dd90da4122f4b9ceb4433f836fbc79ee1eddffca7c09033af81a1939 https://github.com/microsoft/onnxruntime/releases/download/v1.32.0/onnxruntime-linux-aarch64-1.32.0.tgz /ort.tgz

FROM ort-${TARGETARCH} AS ort

# 声音分析模型取自 GHCR 转存镜像（deploy/models/Dockerfile 按 Essentia 官方校验和构建，models.yml 手动发布），发版与 CI 不访问 Essentia 官网。
FROM ghcr.io/qlqqs/roomusic-models:discogs-effnet-1@sha256:218c435001aee97459219a3b160dd7718be76d9c059e06bb609cb1d8ebfa80d0 AS models

FROM --platform=$TARGETPLATFORM golang:1.25.10-bookworm@sha256:154bd7001b6eb339e88c964442c0ad6ed5e53f09844cc818a41ce4ecb3ce3b43 AS embed
ARG TARGETARCH
WORKDIR /src
COPY --from=ort /ort.tgz /
RUN mkdir /sdk && tar -xzf /ort.tgz -C /sdk --strip-components=1
COPY backend/go.mod ./
COPY backend/internal/playback/sonic/*.go ./internal/playback/sonic/
COPY backend/cmd/roomusic-embed/ ./cmd/roomusic-embed/
COPY --from=models /opt/roomusic-embed/ /out/opt/roomusic-embed/
# 模型镜像中的目录被 ADD --chmod=0644 设成了 0644，打包时恢复目录的执行权限。
RUN set -eu; \
    dir=/out/opt/roomusic-embed; mkdir -p "$dir/lib" /out/usr/local/bin /out/usr/share/doc/roomusic/licenses; \
    CGO_ENABLED=1 CGO_CFLAGS=-I/sdk/include CGO_LDFLAGS=-L/sdk/lib go build -tags onnxruntime -trimpath -ldflags="-s -w" -o "$dir/roomusic-embed" ./cmd/roomusic-embed; \
    case "$TARGETARCH" in amd64) loader=ld-linux-x86-64.so.2;; arm64) loader=ld-linux-aarch64.so.1;; esac; \
    libdir=/usr/lib/$(gcc -print-multiarch); \
    for f in "$loader" libc.so.6 libm.so.6 libstdc++.so.6 libgcc_s.so.1 libpthread.so.0 libdl.so.2 librt.so.1; do cp -L "$libdir/$f" "$dir/lib/"; done; \
    cp -L /sdk/lib/libonnxruntime.so.1 "$dir/lib/"; \
    cp /sdk/ThirdPartyNotices.txt /out/usr/share/doc/roomusic/licenses/ONNX-Runtime-ThirdPartyNotices.txt; \
    printf '#!/bin/sh\nd=/opt/roomusic-embed\nexec "$d/lib/%s" --library-path "$d/lib" "$d/roomusic-embed" --model "$d/discogs-effnet-bsdynamic-1.onnx" --heads "$d/heads" "$@"\n' "$loader" > /out/usr/local/bin/roomusic-embed; \
    chmod 0755 /out/usr/local/bin/roomusic-embed; \
    chmod -R u=rwX,go=rX "$dir"

FROM alpine:3.23@sha256:f3d55900449227ae9e237ede521e7b665d53a253b42065ba90b9db9275e198ad AS app
# 与 compose.external-db.yaml 固定的 postgres:18.1-alpine3.23@sha256:aa6eb304ddb6dd26df23d05db4e5cb05af8951cda3e0dc57731b771e0ef4ab29 同主版本和运行身份，避免继承其 VOLUME。
ENV PATH="/usr/libexec/postgresql18:${PATH}"
RUN apk add --no-cache ca-certificates postgresql18 postgresql18-client postgresql18-contrib su-exec \
 && command -v initdb && command -v postgres && command -v su-exec \
 && postgres --version | grep -q '^postgres (PostgreSQL) 18\.' \
 && pg_dump --version | grep -q '^pg_dump (PostgreSQL) 18\.' \
 && test "$(id -u postgres)" = 70 && test "$(id -g postgres)" = 70 \
 && addgroup -S -g 1000 roomusic && adduser -S -D -H -u 1000 -G roomusic roomusic \
 && mkdir -p /app/postgres /data /backups && chown roomusic:roomusic /data /backups && chmod 0700 /backups
COPY --chmod=0755 deploy/production/entrypoint /app/entrypoint
COPY --chmod=0444 deploy/production/postgres/pg_hba.conf /app/postgres/pg_hba.conf
COPY --from=caps /app/roomusic /app/roomusic
RUN --mount=type=bind,from=caps,source=/,target=/caps \
    PATH=/caps/usr/sbin:/caps/sbin:/caps/usr/bin:/caps/bin LD_LIBRARY_PATH=/caps/lib:/caps/usr/lib getcap /app/roomusic | grep -Fx '/app/roomusic cap_net_bind_service=p'
COPY --from=ffmpeg /ffmpeg /usr/local/bin/ffmpeg
COPY --from=fpcalc /out/ /
# 在运行镜像里按应用的调用方式（s16le 管道）算一次合成正弦波的指纹。
RUN /usr/local/bin/fpcalc -version | grep -q '^fpcalc version 1\.6\.2 (' \
 && /usr/local/bin/ffmpeg -v error -f lavfi -i sine=frequency=440:duration=15 -f s16le -ac 1 -ar 11025 - \
  | /usr/local/bin/fpcalc -format s16le -rate 11025 -channels 1 -length 120 -json - | grep -q '"fingerprint": *"[^"]'
COPY --from=embed /out/ /
# 许可文本：ROOMusic 本身（AGPL-3.0），以及随镜像分发的 FFmpeg（GPL-3.0）、fpcalc 与 glibc（LGPL-2.1）。
COPY LICENSE THIRD-PARTY-NOTICES.md /usr/share/doc/roomusic/
COPY deploy/production/licenses/ /usr/share/doc/roomusic/licenses/
USER 1000:1000
# 检查每个小端 float32 的指数位，255 表示无穷或 NaN。
RUN set -eo pipefail; \
    ffmpeg -v error -f lavfi -i sine=frequency=440:duration=5 -ac 1 -ar 16000 -f f32le - | roomusic-embed > /tmp/embedding; \
    test "$(wc -c < /tmp/embedding)" -eq 7140; \
    od -An -v -tu4 /tmp/embedding | awk '{for (i=1; i<=NF; i++) if ($i % 2147483648 >= 2139095040) exit 1}'; \
    rm /tmp/embedding
WORKDIR /app
USER 0:0
RUN mv /etc/passwd /etc/passwd.image && ln -s /tmp/roomusic-passwd /etc/passwd
USER 1000:1000
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5m --start-interval=5s --retries=3 \
 CMD wget -q -O /dev/null http://127.0.0.1:8080/readyz || exit 1
ENTRYPOINT ["/app/entrypoint"]
