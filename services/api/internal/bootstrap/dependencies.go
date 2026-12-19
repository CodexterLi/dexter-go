package bootstrap

import (
	apikeyApp "dexter/services/api/internal/application/apikey"
	sessionApp "dexter/services/api/internal/application/session"
	userApp "dexter/services/api/internal/application/user"
	"dexter/services/api/internal/config"
	"dexter/services/api/internal/domain/apikey"
	"dexter/services/api/internal/domain/passkey"
	"dexter/services/api/internal/domain/user"
	"dexter/services/api/internal/infrastructure/messaging/consumer"
	"dexter/services/api/internal/infrastructure/messaging/publisher"
	grpcserver "dexter/services/api/internal/transport/grpc"
	"dexter/services/api/internal/transport/http/router"
	ws "dexter/services/api/internal/transport/websocket"
)

// Services holds the application service layer dependencies.
type Services struct {
	// Session is the browser session service: what authenticates a signed-in user.
	Session sessionApp.Service
	User    userApp.Service
	ApiKey  apikeyApp.Service
}

// Repositories holds the repository layer dependencies.
type Repositories struct {
	User    user.Repository
	ApiKey  apikey.Repository
	Passkey passkey.Repository
}

// Dependencies is the application-wide dependency container InitializeApp
// fills. It lives in bootstrap so transport packages never see infrastructure
// types.
type Dependencies struct {
	Config           *config.Config
	Services         *Services
	Repositories     *Repositories
	Handlers         *router.Handlers
	WebSocketHub     *ws.Hub
	WebSocketHandler *ws.Handler
	NotifyConsumer   *consumer.NotifyConsumer
	NotifyPublisher  *publisher.NotifyPublisher
	GRPCServer       *grpcserver.Server
}
