// Package swagger serves the wallet API specification and its interactive UI.
package swagger

import (
	_ "embed"
	"maps"
	"net/http"

	"github.com/labstack/echo/v4"
	echoswagger "github.com/swaggo/echo-swagger"
	"sigs.k8s.io/yaml"
)

//go:embed openapi.yaml
var specification []byte

// Register mounts Swagger UI and both document formats under /swagger.
func Register(server *echo.Echo) {
	document, local := mustDocuments(specification)
	server.GET("/swagger/doc.yaml", func(c echo.Context) error {
		return c.Blob(http.StatusOK, "application/yaml", specification)
	})
	server.GET("/swagger/doc.json", func(c echo.Context) error {
		return c.JSON(http.StatusOK, document)
	})
	server.GET("/swagger/local.json", func(c echo.Context) error {
		return c.JSON(http.StatusOK, local)
	})
	server.GET("/swagger/*", echoswagger.EchoWrapHandler(func(config *echoswagger.Config) {
		config.URLs = []string{"local.json"}
	}))
}

func mustDocuments(source []byte) (published, local map[string]any) {
	if err := yaml.UnmarshalStrict(source, &published); err != nil {
		panic("invalid embedded OpenAPI document: " + err.Error())
	}
	components, ok := published["components"].(map[string]any)
	if !ok {
		panic("invalid embedded OpenAPI components")
	}

	// The local UI must never prompt for a production token. Copy only the
	// two objects that differ from the published contract.
	local = maps.Clone(published)
	delete(local, "security")
	localComponents := maps.Clone(components)
	delete(localComponents, "securitySchemes")
	local["components"] = localComponents
	return published, local
}
