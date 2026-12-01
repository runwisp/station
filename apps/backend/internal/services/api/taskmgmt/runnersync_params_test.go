package taskmgmt

import (
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// The daemon's params arrive in declaration order; the stored map keeps each
// one's index as Order so a later dispatch can send them in that order.
func TestToInputDefinition_KeepsDeclarationOrder(t *testing.T) {
	def := toInputDefinition([]msg.RunnerTaskParam{{Key: "zeta", Kind: "arg"}, {Key: "alpha", Type: "number"}})
	if def["zeta"].Order != 0 || def["alpha"].Order != 1 || def["alpha"].Type != domain.TaskParamTypeNumber {
		t.Fatalf("definition = %+v", def)
	}
	if keys := def.Keys(); keys[0] != "zeta" || keys[1] != "alpha" {
		t.Fatalf("keys = %v", keys)
	}
}
