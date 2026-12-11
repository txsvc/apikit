package oauth

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// providerResponse represents a single entry in the GET /auth/providers
// response. Only name and authorize_url are included; secrets such as
// client_secret, token_url, and userinfo_url are never exposed.
type providerResponse struct {
	Name         string `json:"name"`
	AuthorizeURL string `json:"authorize_url"`
}

// handleProviders returns an Echo handler for GET /auth/providers.
// It lists the ready providers in alphabetical order, each with a base
// authorization URL from AuthorizeURL("", ""): client_id and scope are
// pre-populated, state and redirect_uri are not.
//
// A configured provider that is not ready has its discovery document read
// again first, when that is due. While one stays not ready the answer
// carries Cache-Control: no-store instead of public, max-age=300, so that
// no cache keeps the shorter list after the provider came back.
func handleProviders(registry *Registry) echo.HandlerFunc {
	return func(c echo.Context) error {
		registry.Refresh()
		providers, all := registry.Ready()
		result := make([]providerResponse, 0, len(providers))
		for _, p := range providers {
			result = append(result, providerResponse{
				Name:         p.Name(),
				AuthorizeURL: p.AuthorizeURL("", ""),
			})
		}
		cacheControl := "public, max-age=300"
		if !all {
			cacheControl = "no-store"
		}
		c.Response().Header().Set("Cache-Control", cacheControl)
		return c.JSON(http.StatusOK, result)
	}
}
