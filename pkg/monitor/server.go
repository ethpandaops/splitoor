package monitor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	//nolint:gosec // only exposed if pprofAddr config is set
	_ "net/http/pprof"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"

	"github.com/ethpandaops/splitoor/pkg/ethereum"
	"github.com/ethpandaops/splitoor/pkg/monitor/beaconchain"
	"github.com/ethpandaops/splitoor/pkg/monitor/notifier"
	"github.com/ethpandaops/splitoor/pkg/monitor/safe"
	"github.com/ethpandaops/splitoor/pkg/monitor/service"
)

type Server struct {
	log    logrus.FieldLogger
	config *Config

	services  []service.Service
	publisher *notifier.Publisher

	metricsServer *http.Server
	pprofServer   *http.Server
	healthServer  *http.Server

	ethereumPool *ethereum.Pool

	beaconchainClient beaconchain.Client
	safeClient        safe.Client
}

func NewServer(ctx context.Context, log logrus.FieldLogger, conf *Config) (*Server, error) {
	if err := conf.Validate(); err != nil {
		return nil, err
	}

	ethereumPool := ethereum.NewPool(ctx, log, conf.Name, &conf.Ethereum)

	publisher, err := notifier.NewPublisher(ctx, log, conf.Name, conf.Notifier)
	if err != nil {
		return nil, err
	}

	var beaconchainClient beaconchain.Client
	if conf.Beaconchain.Enabled {
		beaconchainClient, err = beaconchain.NewClient(ctx, log, conf.Name, &conf.Beaconchain)
		if err != nil {
			return nil, err
		}
	}

	var safeClient safe.Client
	if conf.Safe.Enabled {
		safeClient, err = safe.NewClient(ctx, log, conf.Name, &conf.Safe)
		if err != nil {
			return nil, err
		}
	}

	services, err := service.CreateServices(ctx, log, conf.Name, &conf.Services, ethereumPool, publisher, beaconchainClient, safeClient)
	if err != nil {
		return nil, err
	}

	return &Server{
		config:            conf,
		log:               log.WithField("component", "server"),
		services:          services,
		publisher:         publisher,
		ethereumPool:      ethereumPool,
		beaconchainClient: beaconchainClient,
		safeClient:        safeClient,
	}, nil
}

// shutdownTimeout bounds how long Start waits for services and HTTP
// servers to stop after SIGINT or SIGTERM.
const shutdownTimeout = 10 * time.Second

func (s *Server) Start(ctx context.Context) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Build every server before any goroutine starts, so stop never races
	// with their creation.
	s.metricsServer = newHTTPServer(s.config.MetricsAddr, metricsHandler())

	if s.config.PProfAddr != nil {
		// nil handler: net/http/pprof registers on http.DefaultServeMux.
		s.pprofServer = newHTTPServer(*s.config.PProfAddr, nil)
	}

	if s.config.HealthCheckAddr != nil {
		s.healthServer = newHTTPServer(*s.config.HealthCheckAddr, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
	}

	g, ctx := errgroup.WithContext(ctx)

	s.serve(g, "metrics", s.metricsServer)
	s.serve(g, "pprof", s.pprofServer)
	s.serve(g, "healthcheck", s.healthServer)

	g.Go(func() error {
		return s.publisher.Start(ctx)
	})

	g.Go(func() error {
		return s.startServices(ctx)
	})

	g.Go(func() error {
		s.ethereumPool.Start(ctx)

		return nil
	})

	g.Go(func() error {
		<-ctx.Done()

		// ctx is already cancelled; give shutdown its own deadline.
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()

		return s.stop(shutdownCtx)
	})

	if err := g.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}

	return nil
}

// serve runs srv in g until it is shut down. A nil srv is skipped.
func (s *Server) serve(g *errgroup.Group, name string, srv *http.Server) {
	if srv == nil {
		return
	}

	g.Go(func() error {
		s.log.WithField("addr", srv.Addr).Infof("Starting %s server", name)

		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("%s server: %w", name, err)
		}

		return nil
	})
}

// stop stops the publisher and services, then shuts every HTTP server down,
// and returns all the errors it met.
func (s *Server) stop(ctx context.Context) error {
	var errs []error

	if err := s.publisher.Stop(ctx); err != nil {
		errs = append(errs, fmt.Errorf("stop publisher: %w", err))
	}

	for _, svc := range s.services {
		if err := svc.Stop(ctx); err != nil {
			errs = append(errs, fmt.Errorf("stop service: %w", err))
		}
	}

	for _, srv := range []*http.Server{s.pprofServer, s.healthServer, s.metricsServer} {
		if srv == nil {
			continue
		}

		if err := srv.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("shut down %s: %w", srv.Addr, err))
		}
	}

	s.log.Info("Server stopped")

	return errors.Join(errs...)
}

func (s *Server) startServices(ctx context.Context) error {
	for _, svc := range s.services {
		if err := svc.Start(ctx); err != nil {
			return err
		}
	}

	return nil
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
	}
}

func metricsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())

	return mux
}
