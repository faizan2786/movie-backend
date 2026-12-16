package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"

	pb "github.com/faizan2786/movie-backend/gen/ratingpb"
	"github.com/faizan2786/movie-backend/pkg/discovery"
	registry "github.com/faizan2786/movie-backend/pkg/discovery/consul"
	"github.com/faizan2786/movie-backend/pkg/pubsub/kafka"
	"github.com/faizan2786/movie-backend/pkg/server"

	"github.com/faizan2786/movie-backend/rating/internal/controller"
	grpcserver "github.com/faizan2786/movie-backend/rating/internal/handler/grpc"
	"github.com/faizan2786/movie-backend/rating/internal/ingester"
	"github.com/faizan2786/movie-backend/rating/internal/repository/memory"
)

const (
	// server configs
	defaultPort             = 8082
	gracefulShutdownTimeout = 5 * time.Second

	// service registry configs
	heartbeatInterval = 1 * time.Second
	deregisterTimeout = 3 * time.Second

	// kafka configs
	brokerAddr = "127.0.0.1" // "localhost"
	topic      = "ratings"
	groupID    = "rating-service"
)

var srvName = discovery.RatingServiceName

func main() {
	if err := run(); err != nil {
		log.Fatalln(err)
	}
}

func run() error {
	var port int
	flag.IntVar(&port, "port", defaultPort, "port to run the service at")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // stop receiving signal notifications as soon as possible (so a second Ctrl+C forces quit)

	// 1) create and register a rating grpc server
	db := memory.NewDB()
	ctlr := controller.New(db)
	srv := newGrpcServer(ctlr)

	// 2) create a tcp listener at given port
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return fmt.Errorf("listen on :%d: %w", port, err)
	}

	// 3) register the service with service registry.
	reg, err := registry.New(discovery.DefaultConsulAddr)
	if err != nil {
		return fmt.Errorf("create consul registry: %w", err)
	}

	addr := fmt.Sprintf("%s:%d", "localhost", port)
	deregister, err := discovery.RegisterWithHeartbeat(ctx, reg, srvName, addr, heartbeatInterval)
	if err != nil {
		return fmt.Errorf("register service: %w", err)
	}

	// 4) create a kafka consumer and subscribe to the "ratings" topic
	subscriber, err := kafka.NewSubscriber([]string{brokerAddr}, groupID)
	if err != nil {
		return fmt.Errorf("create a kafka consumer: %w", err)
	}
	defer subscriber.Close(ctx)
	subscriber.Subscribe(topic)

	// 5) create and start an ingester
	ingstr := ingester.New(ctlr, nil, ingester.RetryOptionsWithDefaults())
	go func() {
		log.Printf("starting ingester...")
		if err := ingstr.Run(ctx, subscriber); err != nil {
			log.Printf("ingester exited with error: %s", err)
		}
	}()

	// 6) run the grpc server with graceful shutdown
	deregisterFunc := func() {
		ctx, cancel := context.WithTimeout(context.Background(), deregisterTimeout)
		defer cancel()
		deregister(ctx)
	}
	return server.ServeGrpc(ctx, srv, listener, gracefulShutdownTimeout, deregisterFunc)
}

// newGrpcServer initialise repo, controller, creates a new rating grpc server and registers it.
func newGrpcServer(ctlr grpcserver.RatingServiceController) *grpc.Server {
	grpcServer := grpcserver.NewServer(ctlr)

	srv := grpc.NewServer()
	pb.RegisterRatingServiceServer(srv, grpcServer)

	// Register reflection service on the server.
	reflection.Register(srv)

	return srv
}
