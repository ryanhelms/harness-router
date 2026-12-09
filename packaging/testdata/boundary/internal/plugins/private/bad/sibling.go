package bad

// A plugin may not import another plugin's tree.
import _ "github.com/ryanhelms/harness-router/internal/plugins/private/other"
