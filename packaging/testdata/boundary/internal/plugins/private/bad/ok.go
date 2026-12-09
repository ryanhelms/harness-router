package bad

// Every import here is inside the boundary.
import (
	_ "fmt"

	_ "github.com/ryanhelms/harness-router"
	_ "github.com/ryanhelms/harness-router/internal/plugins/private/bad/sub"
	_ "github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
	_ "gopkg.in/yaml.v3"
)
