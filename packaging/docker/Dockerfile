FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY agent/ agent/
COPY internal/services/ internal/services/
COPY runtime/ runtime/
COPY cmd/ cmd/
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -o /out/runtime ./cmd/runtime \
    && mkdir -p -m 0700 /data/state \
    && chown 65532:65532 /data/state

FROM scratch
COPY --from=build /out/runtime /runtime
COPY --from=build /data /data
COPY LICENSE packaging/THIRD_PARTY_NOTICES /licenses/
COPY examples/team/Agentfile examples/team/catalog.compose.yaml \
    examples/team/team.compose.yaml examples/team/review.compose.yaml /team/
WORKDIR /team
ENV AGENT_RUNTIME_HOME=/data/state
USER 65532:65532
ENTRYPOINT ["/runtime"]
CMD ["compose", "up", "--foreground", "team.compose.yaml"]
