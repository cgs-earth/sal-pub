package activitypub

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/cgs-earth/sal-pub/internal/store"
	"github.com/cgs-earth/sal-pub/pkg/util"
)

// ServeProxy is the proxyUrl endpoint of a's actor (ActivityPub
// client-to-server): it fetches the object on another server whose id is the
// form value "id", signed as a, and returns it. Clients such as the ap CLI read
// remote objects through it, so servers that require signed fetches answer.
// Only https URLs on public addresses are fetched (see newFederationClient),
// and ids on this server are refused, since clients read those directly.
func (s *Server) ServeProxy(w http.ResponseWriter, r *http.Request, a *store.Actor) {
	id := strings.TrimSpace(r.PostFormValue("id"))
	u, err := url.Parse(id)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		util.ServerError(w, fmt.Errorf("%w: id must be an https URL", util.ErrBadRequest))
		return
	}
	if strings.EqualFold(u.Host, s.domain) {
		util.ServerError(w, fmt.Errorf("%w: %s is on this server; fetch it directly", util.ErrBadRequest, id))
		return
	}

	body, err := s.fetch(r.Context(), a, id)
	if errors.Is(err, errBlockedAddress) {
		// Don't say which address the host resolved to.
		util.ServerError(w, fmt.Errorf("%w: %s is not on a public address", util.ErrForbidden, u.Host))
		return
	}
	if err != nil {
		util.ServerError(w, fmt.Errorf("%w: %v", util.ErrBadGateway, err))
		return
	}
	if !json.Valid(body) {
		util.ServerError(w, fmt.Errorf("%w: %s is not JSON", util.ErrBadGateway, id))
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(body)
}
