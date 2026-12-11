package router

// Every import here is inside the kernel boundary.
import (
	_ "fmt"

	_ "github.com/ryanhelms/harness-router"
	_ "github.com/ryanhelms/harness-router/internal/config"
	_ "github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
	_ "gopkg.in/yaml.v3"
)
