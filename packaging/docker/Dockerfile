FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY compose.go mcp.go ./
COPY runtime/ runtime/
COPY cmd/ cmd/
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -o /out/runtime ./cmd/runtime \
    && mkdir -p -m 0700 /data/state \
    && chown 65532:65532 /data/state

FROM scratch
COPY --from=build /out/runtime /runtime
COPY --from=build /data /data
COPY LICENSE packaging/THIRD_PARTY_NOTICES /licenses/
COPY Agentfile catalog.compose.yaml team.compose.yaml review.compose.yaml /team/
WORKDIR /team
ENV AGENT_RUNTIME_HOME=/data/state
USER 65532:65532
ENTRYPOINT ["/runtime"]
CMD ["compose", "up", "--foreground", "team.compose.yaml"]
