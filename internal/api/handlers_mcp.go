package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/feedweir/feedweir/internal/mcp"
)

const maxMCPRequestBytes = 1 << 20

func (s *Server) handleMCPPost(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}

	raw, err := io.ReadAll(io.LimitReader(r.Body, maxMCPRequestBytes+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, mcp.RPCResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &mcp.RPCError{Code: mcp.CodeParseError, Message: "failed to read request body"},
		})
		return
	}
	if int64(len(raw)) > maxMCPRequestBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "MCP payload too large")
		return
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		writeJSON(w, http.StatusBadRequest, mcp.RPCResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &mcp.RPCError{Code: mcp.CodeInvalidRequest, Message: "empty request body"},
		})
		return
	}

	srv := mcp.NewServerWithVector(s.store, s.vector)
	srv.SetOnEntryProtected(func(entryID int64) {
		if s.store.GetSetting(r.Context(), "archive_media_on_save") == "true" {
			s.triggerArchiveMediaAsync(entryID, false)
		}
	})

	// Support JSON-RPC batch arrays as well as single request objects.
	if trimmed[0] == '[' {
		var batch []mcp.RPCRequest
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			writeJSON(w, http.StatusBadRequest, mcp.RPCResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &mcp.RPCError{Code: mcp.CodeParseError, Message: "invalid JSON-RPC batch"},
			})
			return
		}
		if len(batch) == 0 || len(batch) > 32 {
			writeJSON(w, http.StatusBadRequest, mcp.RPCResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &mcp.RPCError{Code: mcp.CodeInvalidRequest, Message: "batch size must be between 1 and 32"},
			})
			return
		}
		responses := make([]mcp.RPCResponse, 0, len(batch))
		for _, req := range batch {
			if resp := srv.HandleRequest(r.Context(), user.ID, req); resp != nil {
				responses = append(responses, *resp)
			}
		}
		if len(responses) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, responses)
		return
	}
	if trimmed[0] != '{' {
		writeJSON(w, http.StatusBadRequest, mcp.RPCResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &mcp.RPCError{Code: mcp.CodeInvalidRequest, Message: "JSON-RPC request must be an object or array"},
		})
		return
	}

	var req mcp.RPCRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, mcp.RPCResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &mcp.RPCError{Code: mcp.CodeParseError, Message: "invalid JSON"},
		})
		return
	}
	resp := srv.HandleRequest(r.Context(), user.ID, req)
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleMCPGet(w http.ResponseWriter, _ *http.Request) {
	// Per MCP Streamable HTTP specification, stateless servers without an unsolicited SSE stream reply 405.
	w.Header().Set("Allow", "POST, DELETE")
	writeErr(w, http.StatusMethodNotAllowed, "SSE stream not supported; send JSON-RPC requests via POST /api/mcp")
}

func (s *Server) handleMCPDelete(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}
