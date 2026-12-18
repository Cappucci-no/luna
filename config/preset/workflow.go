package preset

import (
	"strings"

	"github.com/Cappucci-no/luna/config"
)

// Workflow holds durable workflow storage settings.
type Workflow struct {
	// Store names where Luna stores workflow run state, read from
	// WORKFLOW_STORE. Built-in stores are database and memory, and packages
	// may register additional stores. When empty, Luna uses memory in tests
	// and database otherwise.
	Store string
	// Connection names the database connection in [Database.Connections] for
	// the database store, read from DB_WORKFLOW_CONNECTION. When empty, Luna
	// uses the default database.
	Connection string
}

func workflowFromEnv(env *config.Env) Workflow {
	return Workflow{
		Store:      strings.ToLower(env.String("WORKFLOW_STORE", "")),
		Connection: env.String("DB_WORKFLOW_CONNECTION", ""),
	}
}
