package daemon

import (
	"net/http"

	"github.com/zhoushoujianwork/easyeda-agent/internal/failureguide"
	"github.com/zhoushoujianwork/easyeda-agent/internal/protocol"
)

// writeActionResponse is the single write path for /action responses. It adds
// the structured failure diagnosis (when absent) without mutating the raw
// response fields, then writes the envelope exactly as before.
func writeActionResponse(w http.ResponseWriter, status int, req *protocol.Request, resp *protocol.Response) {
	attachDiagnosis(req, resp, status)
	writeJSON(w, status, resp)
}

func attachDiagnosis(req *protocol.Request, resp *protocol.Response, status int) {
	if resp == nil || resp.Diagnosis != nil {
		return
	}
	// Successes carry no failure diagnosis; a fake success already got one from
	// writeHealth.annotateDegraded before reaching this point.
	if resp.OK && resp.Error == nil {
		return
	}
	in := failureguide.Input{HTTPStatus: status}
	if req != nil {
		in.Command = req.Command
		in.Action = req.Action
		in.Mutates = requestMutates(req)
	}
	if resp.Error != nil {
		in.Code = resp.Error.Code
		in.Message = resp.Error.Message
		in.Detail = resp.Error.Detail
	}
	if resp.Result != nil {
		if stall, ok := resp.Result["writeStall"]; ok {
			switch ts := stall.(type) {
			case WriteStall:
				in.WriteStallSuspected = ts.Suspected
			case map[string]any:
				in.WriteStallSuspected, _ = ts["suspected"].(string)
			}
		}
	}
	resp.Diagnosis = failureguide.Diagnose(in)
}
