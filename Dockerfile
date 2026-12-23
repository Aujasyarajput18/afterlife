# Afterlife has to be reachable at the address of the computer it runs on, so
# it needs the network of that computer. That works on Linux only:
#
#   docker build -t afterlife .
#   docker run -d --name afterlife --restart unless-stopped --network host \
#     --cap-drop ALL --cap-add NET_BIND_SERVICE -v afterlife:/data afterlife
#
# The key for the dashboard:  docker exec afterlife /afterlife key
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH VERSION=
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /afterlife ./cmd/afterlife

FROM scratch
COPY --from=build /afterlife /afterlife
COPY LICENSE THIRD_PARTY_NOTICES.txt /
ENV STATE_DIRECTORY=/data
VOLUME /data
ENTRYPOINT ["/afterlife"]
CMD ["run", "--at", ":5252"]
