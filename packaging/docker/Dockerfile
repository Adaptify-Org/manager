FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/gohand/go.mod third_party/gohand/
RUN go mod download && go mod verify
COPY third_party/gohand/ third_party/gohand/
COPY agent/ agent/
COPY internal/ internal/
COPY runtime/ runtime/
COPY cmd/ cmd/
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -o /out/manager ./cmd/manager \
    && mkdir -p -m 0700 /data/state \
    && chown 65532:65532 /data/state

FROM scratch
COPY --from=build /out/manager /manager
COPY --from=build /data /data
COPY LICENSE packaging/THIRD_PARTY_NOTICES /licenses/
COPY examples/team/Agentfile examples/team/catalog.compose.yaml \
    examples/team/compose.yaml examples/team/review.compose.yaml /team/
WORKDIR /team
ENV MANAGER_HOME=/data/state
USER 65532:65532
ENTRYPOINT ["/manager"]
CMD ["up", "--foreground"]
