package main

import (
	_ "embed"

	"github.com/jonatronnn/silo-plugin-grabnext/grabnext"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"
)

var version string

//go:embed manifest.json
var manifestJSON []byte

func main() {
	s := grabnext.NewServer(nil)
	runtime.ServeManifestWithOptions(manifestJSON, version,
		runtime.CapabilityServers{EventConsumer: s, HttpRoutes: s}, runtime.WithConfigure(s.Configure))
}
