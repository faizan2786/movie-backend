# Movie Backend

This repository is a Go-based movie backend composed of separate service modules that work together in a shared workspace. It includes the metadata and rating services, each as its own Go module, and the movieapi service, which combines them into a single public API.

## Project structure

The repository is organized as a **multi-module Go workspace** so each service can evolve independently while sharing a common project setup.

### Repo overview

**Workspace and root module with shared code**

- `go.work` — The Go workspace; includes the root module and the three service modules, so local changes in one module are picked up by the others.
- `go.mod` — The root module, `github.com/faizan2786/movie-backend`, which holds the code shared by the services (`pkg/`, `gen/`) and the tools in `cmd/`.

- `pkg/discovery/` — The service registry interface, with Consul and in-memory implementations and heartbeat helpers.
- `pkg/server/` — Helpers to run HTTP and gRPC servers with graceful shutdown.
- `pkg/pubsub/` — The message broker interface, with a Kafka implementation.

**Backend Services modules** (each with its own `go.mod` and README)

- `movieapi/` — The public HTTP API for the backend; see [movieapi/README.md](movieapi/README.md).
- `metadata/` — A movie metadata service for storing and retrieving movie information; see [metadata/README.md](metadata/README.md).
- `rating/` — A rating service for storing per-user ratings and computing the average rating for a record; see [rating/README.md](rating/README.md).

**Protobuf and code generation**

- `proto/` — The `.proto` definitions for `metadata`, `rating` and `movieapi`.
- `gen/` — The Go code generated from `proto/`; don't edit it by hand.
- `buf.yaml`, `buf.gen.yaml` — The Buf config for linting and generating code; see [Protobuf definitions](#protobuf-definitions).

**Tools and local infrastructure**

- `cmd/ratingproducer/` — A small program that publishes sample rating events to the `ratings` Kafka topic.
- `cmd/serializationtest/` — An experiment that compares the size of a message encoded as JSON, XML and Protobuf.
- `compose.yaml` — Runs Consul and Kafka for local development; see [Local infrastructure](#local-infrastructure).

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

## Local infrastructure

[compose.yaml](compose.yaml) runs the infrastructure the services need for local development:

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
