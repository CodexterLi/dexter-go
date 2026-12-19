package bootstrap

import (
	"context"

	"dexter/pkg/infra/database"
	"dexter/pkg/infra/stream"
	apikeyApp "dexter/services/api/internal/application/apikey"
	userApp "dexter/services/api/internal/application/user"
	"dexter/services/api/internal/config"
	"dexter/services/api/internal/infrastructure/messaging/consumer"
	"dexter/services/api/internal/infrastructure/messaging/publisher"
	"dexter/services/api/internal/infrastructure/persistence/postgres"
	"dexter/services/api/internal/infrastructure/persistence/redisstore"
	"dexter/services/api/internal/transport/http/handler"
	"dexter/services/api/internal/transport/http/middleware"
	"dexter/services/api/internal/transport/http/router"
	ws "dexter/services/api/internal/transport/websocket"
)

// InitializeApp builds the application from its configuration file: it is the
// one place where every component meets its dependencies.
//
// The wiring is written by hand, in the order things depend on each other:
// configuration, telemetry, infrastructure, repositories and stores,
// application services, transport, router. To add a component, call its
// constructor here after what it needs and pass it to what needs it; the
// compiler checks the rest.
//
// A constructor that is one call is called right here. Only what takes more
// (reading settings, validating them, building several things) is a Provide
// function, in the file of its subsystem: auth.go, oauth.go, tokens.go,
// telemetry.go, grpc.go.
func InitializeApp(configPath string) (_ *App, err error) {
	// 1. Configuration and telemetry. Telemetry comes first so that whatever
	// is built afterwards is traced from its first call.
	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, err
	}
	shutdownTelemetry, err := ProvideTelemetry(cfg)
	if err != nil {
		return nil, err
	}

	// 2. Infrastructure. A connection opened here is closed again when a
	// later step fails, so a refused start leaves nothing behind.
	db, err := database.NewPostgresDB(databaseConfig(cfg))
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			db.Close()
		}
	}()
	redis, err := database.NewRedisClient(redisConfig(cfg))
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = redis.Close()
		}
	}()

	// 3. Repositories and stores.
	repositories := &Repositories{
		User:    postgres.NewUserRepository(db.GetPool()),
		ApiKey:  postgres.NewApiKeyRepository(db.GetPool()),
		Passkey: postgres.NewPasskeyRepository(db.GetPool()),
	}
	stores := AuthStores{
		Sessions:   redisstore.NewSessionStore(redis.GetClient()),
		Challenges: redisstore.NewChallengeStore(redis.GetClient()),
	}

	// 4. Application services. The session service is where every way of
	// signing in ends; the signer and the verifier are shared by everything
	// that issues or accepts tokens.
	signer, err := ProvideTokenSigner(cfg)
	if err != nil {
		return nil, err
	}
	verifier, err := ProvideTokenVerifier(cfg, signer)
	if err != nil {
		return nil, err
	}
	sessions, err := ProvideSessionService(repositories.User, cfg, signer, verifier, stores)
	if err != nil {
		return nil, err
	}
	services := &Services{
		Session: sessions,
		User:    userApp.NewService(repositories.User, redis),
		ApiKey:  apikeyApp.NewService(repositories.ApiKey),
	}
	walletLogin, err := ProvideWalletUseCase(repositories.User, services.User, cfg, stores, sessions)
	if err != nil {
		return nil, err
	}
	passkeys, err := ProvidePasskeyUseCase(repositories.User, services.User, repositories.Passkey, cfg, stores, sessions)
	if err != nil {
		return nil, err
	}
	oauth, err := ProvideOAuthUseCase(cfg, repositories.User, signer, verifier, stores, redis)
	if err != nil {
		return nil, err
	}

	// 5. Transport: handlers, WebSocket, messaging, gRPC.
	cookies := handler.NewAuthCookies(&cfg.Cookie)
	handlers := &router.Handlers{
		Health:  ProvideHealthHandler(db, redis),
		Auth:    handler.NewAuthHandler(walletLogin, sessions, cookies),
		User:    handler.NewUserHandler(services.User),
		ApiKey:  handler.NewApiKeyHandler(services.ApiKey),
		Passkey: handler.NewPasskeyHandler(passkeys, cookies),
		JWKS:    handler.NewJWKSHandler(verifier),
		// +scaffold:handlers (make new-domain builds the handler of a new domain above this line)
	}
	hub := ws.NewHub()
	wsHandler := ws.NewHandler(hub)
	grpcServer, err := ProvideGRPCServer(cfg)
	if err != nil {
		return nil, err
	}

	// 6. Router. The middleware is assembled here so that the router package
	// does not need to reference application services.
	engine := router.Setup(&router.Dependencies{
		Config:           cfg,
		Handlers:         handlers,
		AuthMiddleware:   middleware.Auth(sessions.Authenticate),
		WebSocketHandler: wsHandler,
		RateLimiter:      redisstore.NewRateLimiter(redis.GetClient()),
		MCP:              ProvideMCPEndpoint(cfg, services, repositories.User, oauth),
	})

	// 7. The application.
	return NewApp(cfg, shutdownTelemetry, db, redis, &Dependencies{
		Config:           cfg,
		Services:         services,
		Repositories:     repositories,
		Handlers:         handlers,
		WebSocketHub:     hub,
		WebSocketHandler: wsHandler,
		NotifyConsumer:   ProvideNotifyConsumer(redis),
		NotifyPublisher:  ProvideNotifyPublisher(redis),
		GRPCServer:       grpcServer,
	}, engine), nil
}

// ProvideHealthHandler provides the health handler with database and Redis
// probes. A new dependency the service cannot work without gets a probe here.
func ProvideHealthHandler(db *database.PostgresDB, redis *database.RedisClient) *handler.HealthHandler {
	return handler.NewHealthHandler(map[string]handler.HealthCheck{
		"db": db.GetPool().Ping,
		"redis": func(ctx context.Context) error {
			return redis.GetClient().Ping(ctx).Err()
		},
	})
}

// ProvideNotifyPublisher provides the notification publisher.
func ProvideNotifyPublisher(redis *database.RedisClient) *publisher.NotifyPublisher {
	pub := stream.NewPublisher(redis.GetClient())
	return publisher.NewNotifyPublisher(pub, stream.StreamUserNotification)
}

// ProvideNotifyConsumer provides the notification consumer.
func ProvideNotifyConsumer(redis *database.RedisClient) *consumer.NotifyConsumer {
	client := stream.NewClient(redis.GetClient())
	return consumer.NewNotifyConsumer(client, "user-ws-consumer", stream.StreamUserNotification, stream.GroupUserWorkers)
}

// databaseConfig maps the database settings to the connection options.
func databaseConfig(cfg *config.Config) *database.PostgresConfig {
	return &database.PostgresConfig{
		Host:            cfg.Database.Host,
		Port:            cfg.Database.Port,
		User:            cfg.Database.User,
		Password:        cfg.Database.Password,
		DBName:          cfg.Database.DBName,
		SSLMode:         cfg.Database.SSLMode,
		RequireAuth:     cfg.Database.RequireAuth,
		MaxConns:        cfg.Database.MaxConns,
		MinConns:        cfg.Database.MinConns,
		ConnMaxLifetime: cfg.Database.ConnMaxLifetime,
	}
}

// redisConfig maps the Redis settings to the connection options.
func redisConfig(cfg *config.Config) *database.RedisConfig {
	return &database.RedisConfig{
		Host:            cfg.Redis.Host,
		Port:            cfg.Redis.Port,
		Username:        cfg.Redis.Username,
		Password:        cfg.Redis.Password,
		DB:              cfg.Redis.DB,
		PoolSize:        cfg.Redis.PoolSize,
		MinIdleConns:    cfg.Redis.MinIdleConns,
		Protocol:        cfg.Redis.Protocol,
		ReadBuffer:      cfg.Redis.ReadBuffer,
		WriteBuffer:     cfg.Redis.WriteBuffer,
		TLSEnabled:      cfg.Redis.TLSEnabled,
		DisableIdentity: cfg.Redis.DisableIdentity,
	}
}
