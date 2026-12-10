// custos-knowledge is the "knowledge" MCP server mcp-gateway runs for
// agents (CONTRACT.md §9a): search approved learnings, read finished
// activities, propose a learning. It speaks MCP on stdio and runs as
// custos-knowledge, in its own SELinux domain (mcpsrv_knowledge_t), the
// only one that writes the learnings (/var/lib/custos/knowledge) besides
// root. The gateway tells it which agent it serves
// (MCP_GATEWAY_PRINCIPAL), as the delegation server's.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/sdrahn/custos/internal/delegate"
	"github.com/sdrahn/custos/internal/gatewayconf"
	"github.com/sdrahn/custos/internal/journal"
	"github.com/sdrahn/custos/internal/knowledge"
	"github.com/sdrahn/custos/internal/knowledge/server"
	"github.com/sdrahn/custos/internal/launcher"
)

func main() {
	issuers, err := gatewayconf.AgentIssuers("/")
	var who string
	if err == nil {
		who, err = delegate.Delegator(os.Getenv(delegate.PrincipalEnv), issuers)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "custos-knowledge:", err)
	}
	s := &server.Server{Store: knowledge.Store{Dir: knowledge.Dir}, Agent: who, Why: err,
		Log: journal.NewAs("custos-knowledge", who, os.Stderr)}
	if err := s.Serve(context.Background(), launcher.Version); err != nil {
		fmt.Fprintln(os.Stderr, "custos-knowledge:", err)
		os.Exit(1)
	}
}
