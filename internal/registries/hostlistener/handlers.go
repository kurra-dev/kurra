package hostlistener

import (
	"fmt"
	"net/http"
	"sync"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Env is what a handler factory gets to build its handler.
type Env struct {
	BaseDomain registries.BaseDomain
}

// HandlerFactory builds the handler for one ecosystem's hostname-addressed
// registries. The handler finds the registry the request resolved to with
// registries.FromContext(r.Context()).
type HandlerFactory func(Env) http.Handler

var (
	handlersMu sync.Mutex
	handlers   = map[string]HandlerFactory{}
)

// RegisterHostnameHandler installs the factory for an ecosystem's
// hostname-addressed registries. Call it at start-up, before the listener is
// built. It panics on an ecosystem that is not hostname-addressed (docker,
// helm and terraform), a nil factory or a second registration, which are
// programming errors.
func RegisterHostnameHandler(eco string, factory HandlerFactory) {
	e, ok := ecosystem.Parse(eco)
	d, _ := ecosystem.Get(e)
	if !ok || d.Hostname == ecosystem.HostnameNever {
		panic(fmt.Sprintf("hostlistener: %q registries are not hostname-addressed", eco))
	}
	if factory == nil {
		panic("hostlistener: nil handler factory for " + eco)
	}
	handlersMu.Lock()
	defer handlersMu.Unlock()
	if _, dup := handlers[eco]; dup {
		panic("hostlistener: handler already registered for " + eco)
	}
	handlers[eco] = factory
}

func registeredFactories() map[string]HandlerFactory {
	handlersMu.Lock()
	defer handlersMu.Unlock()
	out := make(map[string]HandlerFactory, len(handlers))
	for k, v := range handlers {
		out[k] = v
	}
	return out
}
