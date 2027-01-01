FROM golang:1.26.12 AS development

WORKDIR /app

COPY . .
RUN go mod download

CMD ["go", "run", "."]

FROM golang:1.26.12 AS builder

WORKDIR /app

COPY . .
RUN go mod download

RUN CGO_ENABLED=0 GOOS=linux go build -o /tails-social-go

FROM alpine:3.25.1 AS production

WORKDIR /

COPY --from=builder /tails-social-go /

CMD ["/tails-social-go"]