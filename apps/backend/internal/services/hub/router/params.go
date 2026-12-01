package router

import (
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// wireParams maps a dispatch's declared parameters to the wire's, in the order
// given. An empty kind is an arg and an empty type a string, as the daemon reads
// an unset one. Nil when there are none, so a config spec sends no params.
func wireParams(in []msg.RunnerTaskParam) []daemon.TaskParam {
	if len(in) == 0 {
		return nil
	}
	out := make([]daemon.TaskParam, 0, len(in))
	for _, p := range in {
		kind := daemon.ParamKind(p.Kind)
		if kind == "" {
			kind = daemon.ParamKindArg
		}
		typ := daemon.ParamType(p.Type)
		if typ == "" {
			typ = daemon.ParamTypeString
		}
		out = append(out, daemon.TaskParam{
			Key:         p.Key,
			Kind:        kind,
			Type:        typ,
			Required:    p.Required,
			Default:     p.Default,
			Choices:     p.Choices,
			AllowCustom: p.AllowCustom,
			Description: p.Description,
		})
	}
	return out
}
