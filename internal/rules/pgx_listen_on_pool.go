package rules

import (
	"fmt"
	"go/ast"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type pgxListenOnPoolRule struct{}

// NewPGXListenOnPoolRule constructs the rule that reports LISTEN sent
// through a connection pool.
func NewPGXListenOnPoolRule() Rule {
	return pgxListenOnPoolRule{}
}

func (pgxListenOnPoolRule) Metadata() Metadata {
	return Metadata{
		ID: "pgx-listen-on-pool",
		Summary: "detects LISTEN and UNLISTEN sent through a connection pool",
		Documentation: "Postgres delivers notifications to the session that ran LISTEN. A pool runs each Exec or Query on whichever connection is free and returns it right after, so the LISTEN subscribes a connection that nothing reads from, and that connection is later handed to unrelated work while still subscribed. WaitForNotification must run on the same connection, held for as long as notifications are wanted. This rule reports constant LISTEN and UNLISTEN statements passed to Exec, Query or QueryRow on a *pgxpool.Pool or *sql.DB. Use pgxpool.Pool.Acquire and the acquired connection's Conn().WaitForNotification, or a dedicated pgx.Conn.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only constant statements are read, and only calls whose method is declared on pgxpool.Pool or database/sql.DB, including methods promoted through embedding; wrappers around a pool are not followed.",
			"LISTEN inside a pgxpool or database/sql transaction followed by a commit, LISTEN on an acquired pgxpool.Conn that is then released, pgx v4's pgxpool, and LISTEN passed to Prepare are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Listen on a held connection",
				Incorrect: "_, err := pool.Exec(ctx, \"LISTEN jobs\")",
				Correct: "conn, err := pool.Acquire(ctx)\nif err != nil { return err }\ndefer conn.Release()\nif _, err := conn.Exec(ctx, \"LISTEN jobs\"); err != nil { return err }\nnotification, err := conn.Conn().WaitForNotification(ctx)",
			},
		},
	}
}

// poolListenMethods maps the package path and type name of each pool to
// the methods that run one statement on whichever connection is free.
var poolListenMethods = map[string]map[string]map[string]int{
	"github.com/jackc/pgx/v5/pgxpool": {"Pool": pgxQueryArguments},
	databaseSQLPackagePath: {"DB": sqlQueryArguments},
}

var poolListenMessages = map[string]string{
	"LISTEN": "LISTEN through a pool subscribes a connection nothing reads from",
	"UNLISTEN": "UNLISTEN through a pool unsubscribes whichever idle connection runs it, not the listening one",
}

var poolListenHelps = map[string]string{
	"LISTEN": "acquire a connection, LISTEN on it and call WaitForNotification on the same connection",
	"UNLISTEN": "run UNLISTEN on the connection that ran LISTEN, or release that connection",
}

func (pgxListenOnPoolRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, isCall := node.(*ast.CallExpr)
	if !isCall || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"pgx-listen-on-pool requires a call expression with type information",
		)
	}
	info := ctx.Info()
	target, resolved := resolveMethodCall(info, call)
	if !resolved || target.method == "Prepare" || target.method == "PrepareContext" {
		return nil, nil
	}
	if _, pooled := poolListenMethods[target.path][target.typeName][target.method]; !pooled {
		return nil, nil
	}
	source, constant := callQuerySource(info, call)
	if !constant {
		return nil, nil
	}
	statement := ""
	for _, scanned := range sqlscan.Scan(source.Text).Statements {
		if scanned.Keyword == "LISTEN" || scanned.Keyword == "UNLISTEN" {
			statement = scanned.Keyword
			break
		}
	}
	if statement == "" {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "listen-on-pool",
			Message: poolListenMessages[statement],
			Range: range_,
			Help: poolListenHelps[statement],
		},
	}, nil
}
