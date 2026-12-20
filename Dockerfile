FROM --platform=$BUILDPLATFORM golang:alpine AS builder

# The builder runs on the native platform; the binary is cross-compiled for the
# target, so the arm64 image is not built under QEMU.
ARG TARGETOS
ARG TARGETARCH

RUN apk --no-cache add git

# allow to cache the go mod download
COPY go.mod go.sum /go/src/matterbridge/
COPY contrib/matterbridge-hub/go.mod contrib/matterbridge-hub/go.sum /go/src/matterbridge/contrib/matterbridge-hub/
RUN cd /go/src/matterbridge && go mod download \
  && cd contrib/matterbridge-hub && go mod download

COPY . /go/src/matterbridge

RUN cd /go/src/matterbridge && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -tags goolm -ldflags "-X github.com/matterbridge-org/matterbridge/version.GitHash=$(git log --pretty=format:'%h' -n 1)" -o /bin/matterbridge
RUN cd /go/src/matterbridge/contrib/matterbridge-hub && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /bin/matterbridge-hub .

FROM alpine
RUN apk --no-cache add ca-certificates mailcap \
  && addgroup -S -g 10001 matterbridge \
  && adduser -S -D -H -u 10001 -G matterbridge matterbridge
COPY --from=builder /bin/matterbridge /bin/matterbridge
COPY --from=builder /bin/matterbridge-hub /bin/matterbridge-hub
RUN mkdir /etc/matterbridge \
  && touch /etc/matterbridge/matterbridge.toml \
  && ln -sf /matterbridge.toml /etc/matterbridge/matterbridge.toml
USER 10001:10001
ENTRYPOINT ["/bin/matterbridge", "-conf", "/etc/matterbridge/matterbridge.toml"]
