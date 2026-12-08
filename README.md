# Movie Backend

This repository is a Go-based movie backend composed of separate service modules that work together in a shared workspace. It includes the metadata and rating services, each as its own Go module, and the movieapi service, which combines them into a single public API.

## Project structure

The repository is organized as a **multi-module Go workspace** so each service can evolve independently while sharing a common project setup.

### Repo overview

```text
movie-backend/
├── go.work               # Go workspace: the root module + the three service modules
├── go.mod                # root module (github.com/faizan2786/movie-backend)
├── pkg/                  # shared code used by the backend services
│   ├── discovery/        # service registry interface (Consul and in-memory implementations)
│   ├── server/           # HTTP and gRPC servers with graceful shutdown
│   └── pubsub/           # message broker interface (Kafka implementation)
├── movieapi/             # public HTTP API service module, see movieapi/README.md
├── metadata/             # movie metadata gRPC service module, see metadata/README.md
├── rating/               # rating gRPC service module, see rating/README.md
├── proto/                # .proto definitions for metadata, rating and movieapi
├── gen/                  # Go code generated from proto/ (don't edit by hand)
├── buf.yaml              # Buf module and lint config
├── buf.gen.yaml          # Buf code generation config
├── cmd/
│   ├── ratingproducer/       # publishes sample rating events to Kafka
│   └── serializationtest/    # compares JSON, XML and Protobuf serialised message sizes and speed
└── docker-compose.yaml   # Infrastructure services for local development
```

Each service module has its own `go.mod`, `main.go` and README, and an `internal/` folder for its handler, controller and repository or gateway layers.

## Backend Services

| Service    | Default address  | Role                                                              |
| ---------- | ---------------- | ----------------------------------------------------------------- |
| `movieapi` | `localhost:8083` | Public HTTP API server; calls `metadata` and `rating` over gRPC   |
| `metadata` | `localhost:8081` | gRPC service that stores movie metadata                           |
| `rating`   | `localhost:8082` | gRPC service that stores ratings and computes averages            |

Each service accepts a `-port` flag to override its default port (e.g. `go run ./rating -port 9082`), so you can run several instances of the same service.

```text
client ──HTTP──▶ movieapi ──gRPC──┬──▶ metadata
                                  └──▶ rating
```

## Protobuf definitions

The `.proto` files live in `proto/` directory, and the generated Go code lives in `gen/` folder (e.g. `proto/metadata/` generates `gen/metadatapb/`). There are definitions for `metadata`, `rating`, and `movieapi`; the `movieapi` gRPC API is implemented but not served yet.

Code is generated with [Buf](https://buf.build/docs/), configured using [buf.yaml](buf.yaml) and [buf.gen.yaml](buf.gen.yaml) files. This requires `buf` CLI and `protoc-gen-go` and `protoc-gen-go-grpc` plugins to be installed locally.

After changing a `.proto` file, run the following commands from the repository root to format, lint and generate code from `.proto` files:

```sh
buf format -w   # fix the formatting
buf lint        # run the buf linter on .proto files
buf generate    # generate the code
```

## Service discovery

Services find each other through a [Consul](https://developer.hashicorp.com/consul) registry at `localhost:8500`, using the shared `pkg/discovery` package:

- On startup, each service registers an instance with its address and sends a heartbeat every second; Consul marks an instance unhealthy if it misses heartbeats for 5 seconds.
- `movieapi` looks up the healthy `metadata` and `rating` instances for each request and picks one at random. It keeps one gRPC connection per instance address and reuses it across requests.

Once you run the local infrastructure via docker compose (see [Local Infrastructure](#local-infrastructure) section below), Consul UI will be available at <http://localhost:8500>, where you can see the registered services and their health.

## Graceful shutdown

- On shutdown, e.g. on `SIGINT` (Ctrl+C) or `SIGTERM`, each service deregisters its instance before draining in-flight requests.
- In-flight requests get up to 5 seconds to finish before the remaining connections are closed, and a second Ctrl+C during shutdown forces the service to quit.

## Kafka

Rating events are published and consumed through the `Publisher` and `Subscriber` interfaces defined in [pkg/pubsub](pkg/pubsub/pubsub.go). The [pkg/pubsub/kafka](pkg/pubsub/kafka/kafka.go) package implements them for Kafka using the [confluent-kafka-go](https://github.com/confluentinc/confluent-kafka-go) client:

- A `Publisher` is safe for concurrent use, so a single instance can be shared, e.g. one per process. Messages are published asynchronously; call `Flush` to wait for buffered messages to be sent or `Close` when done.
- A `Subscriber` is not safe for concurrent use, so use one per goroutine. To consume in parallel, run several subscribers with the same group ID, and Kafka spreads the topic partitions across them.
- Subscribers commit offsets manually with `Commit` and start consuming from the earliest offset when their group has no committed offset.

The local broker creates topics automatically, with 3 partitions by default. To publish sample events to the `ratings` topic, start the local infrastructure and run:

```sh
go run ./cmd/ratingproducer
```

## Local infrastructure

[docker-compose.yaml](docker-compose.yaml) runs the infrastructure the services need for local development:

| Container | Address                                          | Used for                                         |
| --------- | ------------------------------------------------ | -----------------------------------------------  |
| `consul`  | `localhost:8500` (HTTP), `localhost:8600` (DNS)  | Service discovery                                |
| `kafka`   | `localhost:9092`                                 | Rating events (a single-node KRaft Kafka broker) |

Run these commands from the repository root:

```sh
docker compose up -d   # start Consul and Kafka
docker compose ps      # check the containers are running
docker compose down    # stop and remove the containers
```

## Development and Testing

Start the local infrastructure first, since every service registers with Consul on startup and exits if it can't.

Run go commands for the relevant module directory from the workspace root to test or start backend services, for example:

- `go test ./metadata/...` & `go run ./metadata`
- `go test ./rating/...` & `go run ./rating`
- `go test ./movieapi/...` & `go run ./movieapi`

The movieapi service depends on the other two services, so start `metadata` and `rating` before `movieapi`.
