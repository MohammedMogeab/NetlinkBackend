package aaa

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

// This is the seam between FreeRADIUS and us.
//
// FreeRADIUS reads the RADIUS packet, checks the router's shared secret, and
// then asks this service what to do. It does that with rlm_rest, over HTTP on
// localhost.
//
// rlm_rest decides what to do from the HTTP status code:
//
//	200  →  ok       apply the attributes we returned  (Access-Accept)
//	401  →  reject                                     (Access-Reject)
//	204  →  noop     nothing to add
//	5xx  →  fail     FreeRADIUS falls back to its own handling
//
// So a rejection is a 401 with no body, and an acceptance is a 200 carrying
// the attributes to put in the reply.

// Handler serves the endpoints FreeRADIUS calls.
type Handler struct {
	svc *Service
	log *slog.Logger
}

func NewHandler(svc *Service, log *slog.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

func (h *Handler) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /radius/authorize", h.authorize)
	mux.HandleFunc("POST /radius/accounting", h.accounting)
	mux.HandleFunc("GET /healthz", h.health)
	return mux
}

// attr is one attribute in the shape rlm_rest expects.
//
//	"Session-Timeout": { "type": "integer", "value": [3600] }
type attr struct {
	Type  string `json:"type"`
	Value []any  `json:"value"`
}

func str(v string) attr { return attr{Type: "string", Value: []any{v}} }
func num(v int64) attr  { return attr{Type: "integer", Value: []any{v}} }

// authorizeRequest is what the FreeRADIUS rest module sends us.
//
// The field names are the RADIUS attribute names, so the FreeRADIUS side of
// this contract can be read next to the Go side without translation.
type authorizeRequest struct {
	UserName      string `json:"User-Name"`
	UserPassword  string `json:"User-Password"`
	NASIdentifier string `json:"NAS-Identifier"`
	NASIPAddress  string `json:"NAS-IP-Address"`
	CallingStatID string `json:"Calling-Station-Id"`
	CalledStatID  string `json:"Called-Station-Id"`
}

func (h *Handler) authorize(w http.ResponseWriter, r *http.Request) {
	var req authorizeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		h.log.Warn("bad authorize body", "err", err)
		http.Error(w, "", http.StatusBadRequest)
		return
	}

	resp, err := h.svc.Authorize(r.Context(), AuthRequest{
		Login:         req.UserName,
		Password:      req.UserPassword,
		NASIdentifier: req.NASIdentifier,
		NASIPAddress:  req.NASIPAddress,
		CallingStatID: req.CallingStatID,
		CalledStatID:  req.CalledStatID,
	})
	if err != nil {
		// Something is wrong on our side. 500 makes FreeRADIUS treat it as
		// a failure rather than a rejection, which keeps a database problem
		// from looking like every customer suddenly having a bad code.
		h.log.Error("authorize failed", "err", err)
		http.Error(w, "", http.StatusInternalServerError)
		return
	}

	if !resp.Accept {
		w.Header().Set("X-NetLink-Reason", string(resp.Reason))
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	out := map[string]attr{
		"control:Auth-Type":           str("Accept"),
		"reply:Session-Timeout":       num(int64(resp.SessionTimeout / time.Second)),
		"reply:Acct-Interim-Interval": num(int64(resp.InterimInterval / time.Second)),
		"reply:Mikrotik-Rate-Limit":   str(resp.RateLimit),
	}

	// Idle-Timeout closes a session that stops passing traffic. Only sent
	// when the package asks for one — mainly the time-based packages, where
	// a customer who walks away would otherwise drain his hours for nothing.
	if resp.IdleTimeout > 0 {
		out["reply:Idle-Timeout"] = num(int64(resp.IdleTimeout / time.Second))
	}

	// Mikrotik-Total-Limit is a 32-bit attribute, so a quota above 4 GiB
	// does not fit in it. Both halves are sent, or neither.
	//
	// Neither is the case for an unlimited package. Sending a zero would
	// tell the router the customer has no data at all.
	if resp.SendDataLimit {
		out["reply:Mikrotik-Total-Limit"] = num(int64(resp.DataLimitLow))
		if resp.DataLimitGigawords > 0 {
			out["reply:Mikrotik-Total-Limit-Gigawords"] = num(int64(resp.DataLimitGigawords))
		}
	}

	writeJSON(w, http.StatusOK, out)
}

// accountingRequest is one Accounting-Request.
type accountingRequest struct {
	StatusType    string `json:"Acct-Status-Type"`
	UserName      string `json:"User-Name"`
	SessionID     string `json:"Acct-Session-Id"`
	NASIdentifier string `json:"NAS-Identifier"`
	FramedIP      string `json:"Framed-IP-Address"`
	NASPortID     string `json:"NAS-Port-Id"`

	// Both halves of each pair. Reading only the octets field undercounts
	// every session above 4 GiB.
	InputOctets     string `json:"Acct-Input-Octets"`
	InputGigawords  string `json:"Acct-Input-Gigawords"`
	OutputOctets    string `json:"Acct-Output-Octets"`
	OutputGigawords string `json:"Acct-Output-Gigawords"`
	SessionTime     string `json:"Acct-Session-Time"`

	TerminateCause string `json:"Acct-Terminate-Cause"`
}

func (h *Handler) accounting(w http.ResponseWriter, r *http.Request) {
	var req accountingRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		h.log.Warn("bad accounting body", "err", err)
		http.Error(w, "", http.StatusBadRequest)
		return
	}

	err := h.svc.Account(r.Context(), AcctRequest{
		Type:          AcctType(req.StatusType),
		Login:         req.UserName,
		AcctSessionID: req.SessionID,
		NASIdentifier: req.NASIdentifier,
		FramedIP:      req.FramedIP,
		NASPortID:     req.NASPortID,

		InputOctets:     u32(req.InputOctets),
		InputGigawords:  u32(req.InputGigawords),
		OutputOctets:    u32(req.OutputOctets),
		OutputGigawords: u32(req.OutputGigawords),
		SessionSeconds:  i64(req.SessionTime),

		TerminateCause: req.TerminateCause,
	})
	if err != nil {
		// A 500 makes the router send this packet again later, which is
		// what we want: accounting is money, and losing it quietly is worse
		// than handling it twice. Every path here is idempotent.
		h.log.Error("accounting failed", "err", err,
			"acct_session", req.SessionID)
		http.Error(w, "", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"time":   time.Now().UTC().Format(time.RFC3339),
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// FreeRADIUS sends numbers as JSON strings. A missing or unreadable value is
// zero rather than an error: refusing the whole packet because one counter
// was odd would throw away the rest of the usage with it.
func u32(s string) uint32 {
	v, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0
	}
	return uint32(v)
}

func i64(s string) int64 {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return v
}
