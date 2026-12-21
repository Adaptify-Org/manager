# Optional development images. Build from stdin, without the checkout or logins.
FROM golang:1.26-alpine AS minimal
RUN apk add --no-cache bash diffutils git jq nodejs npm patch python3 ripgrep shellcheck shfmt

# Manager still invokes /bin/sh. Use standard GNU command options without aliases.
FROM minimal AS tools
RUN apk add --no-cache coreutils curl file findutils grep make procps-ng sed sqlite

# Optional Go race detector and C builds. No application dependencies included.
ARG WITH_CGO=0
RUN case "$WITH_CGO" in 0) ;; 1) apk add --no-cache gcc musl-dev ;; *) exit 2 ;; esac

# Explicit --target jobs. No services start automatically. Keep queue state
# under session-local /tmp rather than the optionally checkpointed /work.
FROM tools AS jobs
RUN apk add --no-cache pueue tmux && \
    printf '%s\n' 'shared:' '  pueue_directory: /tmp/pueue' \
      '  runtime_directory: /tmp/pueue' '  alias_file: /tmp/pueue/aliases.yml' \
      > /etc/pueue.yml
ENV PUEUE_CONFIG_PATH=/etc/pueue.yml

# The default image does not include job services or their configuration.
FROM tools AS dev
