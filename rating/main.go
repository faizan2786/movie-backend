package main

import (
	"context"
	"errors"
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
	brokerAddr       = "127.0.0.1" // "localhost"
	topic            = "ratings"
	numIngestWorkers = 2                // i.e. number of kafka consumers for "ratings" topic
	groupID          = "rating-service" // kafka consumer group id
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

	// 4) make error channels for async workers
	const numWorkers = numIngestWorkers + 1
	errCh := make(chan error, numWorkers)
	defer close(errCh)

	// 5) run the ingesters as async workers
	for i := range numIngestWorkers {
		go runIngester(ctx, i+1, ctlr, errCh)
	}

	// 6) start the grpc server with graceful shutdown asynchronously
	go startGrpcServer(ctx, srv, listener, deregister, errCh)

	// log worker errors as they occur
	var errs error
	for range numWorkers {
		err := <-errCh
		if err != nil {
			log.Println(err)
		}
		errs = errors.Join(errs, err)
	}

	return errs
}

// newGrpcServer creates a new rating grpc server and registers it.
func newGrpcServer(ctlr grpcserver.RatingServiceController) *grpc.Server {
	grpcServer := grpcserver.NewServer(ctlr)

	srv := grpc.NewServer()
	pb.RegisterRatingServiceServer(srv, grpcServer)

	// Register reflection service on the server.
	reflection.Register(srv)

	return srv
}

// startGrpcServer start serving on the given grpc server using given listener.
// On exit, it returns an error on the errCh.
func startGrpcServer(ctx context.Context,
	srv *grpc.Server,
	l net.Listener,
	deregisterFunc func(context.Context),
	errCh chan<- error) {

	// create a de-register function with its own deadline
	// (it will be called before the server shuts down)
	beforeShutdown := func() {
		ctx, cancel := context.WithTimeout(context.Background(), deregisterTimeout)
		defer cancel()
		deregisterFunc(ctx)
	}
	err := server.ServeGrpc(ctx, srv, l, gracefulShutdownTimeout, beforeShutdown)
	if err != nil {
		errCh <- fmt.Errorf("grpc server exited with error: %w", err)
	} else {
		errCh <- nil
	}
}

// runIngester creates a kafka consumer for rating events, initialise an ingester and runs it.
// It returns any error on the errCh.
func runIngester(ctx context.Context, id int, ctlr ingester.RatingServiceController, errCh chan<- error) {

	// 1) create a kafka consumer and subscribe to the "ratings" topic
	subscriber, err := kafka.NewSubscriber([]string{brokerAddr}, groupID)
	if err != nil {
		errCh <- fmt.Errorf("ingester-%d: create a kafka consumer: %w", id, err)
		return
	}
	defer subscriber.Close(ctx)

	if err := subscriber.Subscribe(topic); err != nil {
		errCh <- fmt.Errorf("ingester-%d: subscribe to %q topic: %w", id, topic, err)
		return
	}

	// 2) create and start an ingester
	ingstr := ingester.New(ctlr, nil, ingester.RetryOptionsWithDefaults())

	log.Printf("starting ingester-%d...", id)
	err = ingstr.Run(ctx, subscriber)
	if err != nil {
		errCh <- fmt.Errorf("ingester-%d exited with error: %w", id, err)
	} else {
		errCh <- nil
	}
}
