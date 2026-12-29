FROM docker.io/library/golang:1.27-alpine AS build

RUN apk add --no-cache gcc musl-dev

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .

# The tag replaces slow functions of musl, see internal/cstring.
RUN go build -tags musl -ldflags='-s -w -extldflags "-static"' -o /bashistdb .
RUN mkdir /data

FROM gcr.io/distroless/static:nonroot

ENV USER=bashistdb
ENV HOME=/data

COPY --from=build /bashistdb /usr/local/bin/bashistdb
# A new volume takes its owner from here. Without it, it would belong to root and
# the server, which runs as nonroot (65532), could not create its database.
COPY --from=build --chown=65532:65532 /data /data

VOLUME /data
EXPOSE 25625

ENTRYPOINT ["bashistdb"]
CMD ["-server"]
