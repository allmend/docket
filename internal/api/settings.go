package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/allmend/docket/internal/model"
	"github.com/allmend/docket/internal/service"
	"github.com/google/uuid"
)

func (h *Handler) SettingsPage(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = "tokens"
	}

	members, _ := h.tokens.ListMembers(r.Context(), orgID)
	tokenList := h.tokenList(r, orgID)
	agents := h.agentRows(r, orgID)
	stats, _ := h.comments.AgentRunStats(r.Context(), orgID)

	h.render(w, "settings.html", h.pageData(r, map[string]any{
		"Members":          members,
		"Tokens":           tokenList,
		"Agents":           agents,
		"AgentStats":       stats,
		"AgentStatsTotals": agentStatsTotals(stats),
		"Tab":              tab,
		// settings.html is shared with the workspace-settings branch; this is
		// the org-level view, which has no team, tracks or columns.
		"Team":    nil,
		"Tracks":  nil,
		"Columns": nil,
		"Board":   nil,
	}))
}

func agentStatsTotals(rows []model.AgentRunStats) map[string]any {
	if len(rows) == 0 {
		return nil
	}
	var runs, code int
	var tokens, wall int64
	for _, r := range rows {
		runs += r.Runs
		code += r.CodeRuns
		tokens += r.TotalTokens
		wall += r.WallMs
	}
	sum := model.AgentRunStats{TotalTokens: tokens, WallMs: wall}
	return map[string]any{
		"Runs":          runs,
		"CodeRuns":      code,
		"TokensDisplay": sum.TokensDisplay(),
		"WallDisplay":   sum.WallDisplay(),
	}
}

func (h *Handler) agentRows(r *http.Request, orgID uuid.UUID) []map[string]any {
	agents, _ := h.tokens.ListAgents(r.Context(), orgID)
	out := make([]map[string]any, 0, len(agents))
	for _, a := range agents {
		tokens, _ := h.tokens.ListForUser(r.Context(), orgID, a.ID)
		var active *model.APIToken
		for i := range tokens {
			if !tokens[i].IsRevoked() {
				t := tokens[i]
				active = &t
				break
			}
		}
		out = append(out, map[string]any{
			"User":  a,
			"Token": active,
		})
	}
	return out
}

func (h *Handler) CreateAgent(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	if !parseForm(w, r) {
		return
	}
	plaintext, agent, _, err := h.tokens.CreateAgent(r.Context(), orgID, r.FormValue("username"), r.FormValue("name"))
	if err != nil {
		if errors.Is(err, service.ErrUserExists) || errors.Is(err, service.ErrInvalidInput) {
			h.renderAgents(w, r, err.Error(), "", "")
			return
		}
		slog.Error("create agent", "org_id", orgID, "err", err)
		http.Error(w, "failed to create agent", http.StatusInternalServerError)
		return
	}
	_ = agent
	h.renderAgents(w, r, "", plaintext, "")
}

func (h *Handler) RegenerateAgentToken(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	agentID, ok := pathUUID(w, r, "userID")
	if !ok {
		return
	}
	plaintext, _, err := h.tokens.RegenerateAgentToken(r.Context(), orgID, agentID)
	if err != nil {
		serviceError(w, err, "failed to regenerate token")
		return
	}
	h.renderAgents(w, r, "", plaintext, "")
}

func (h *Handler) SetAgentActive(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	targetID, ok := pathUUID(w, r, "userID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	var active bool
	switch r.FormValue("active") {
	case "true":
		active = true
	case "false":
		active = false
	default:
		http.Error(w, "active must be true or false", http.StatusBadRequest)
		return
	}
	u := h.auth.GetUser(r.Context(), orgID, targetID)
	if u == nil || !u.IsAgent() {
		http.Error(w, "agent not found", http.StatusNotFound)
		return
	}
	if err := h.auth.SetMemberActive(r.Context(), orgID, actorID, targetID, active); err != nil {
		if errors.Is(err, service.ErrInvalidInput) {
			h.renderAgents(w, r, inputMessage(err), "", "")
			return
		}
		serviceError(w, err, "failed to update agent")
		return
	}
	notice := "Agent deactivated. Its API tokens have been revoked."
	if active {
		notice = "Agent reactivated. Mint a new token to restore access."
	}
	h.renderAgents(w, r, "", "", notice)
}

func (h *Handler) renderAgents(w http.ResponseWriter, r *http.Request, errMsg, plaintext, notice string) {
	orgID := service.OrgIDFromContext(r.Context())
	h.render(w, "settings-agents-partial.html", map[string]any{
		"Agents":    h.agentRows(r, orgID),
		"Error":     errMsg,
		"Plaintext": plaintext,
		"Notice":    notice,
	})
}

// tokenList loads the org's API tokens with Revocable stamped for the viewer, so
// the revoke button only appears where the server will honour it.
func (h *Handler) tokenList(r *http.Request, orgID uuid.UUID) []model.APIToken {
	tokens, _ := h.tokens.List(r.Context(), orgID)
	userID := service.UserIDFromContext(r.Context())
	role := service.RoleFromContext(r.Context())
	for i := range tokens {
		tokens[i].Revocable = service.CanRevokeToken(&tokens[i], userID, role)
	}
	return tokens
}

func (h *Handler) CreateToken(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())

	if !parseForm(w, r) {
		return
	}

	name := r.FormValue("name")
	scope := model.TokenScope(r.FormValue("scope"))
	if name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}
	if scope != model.ScopeMetricsRead && scope != model.ScopeAPIRead && scope != model.ScopeAPIWrite {
		http.Error(w, "invalid scope", http.StatusBadRequest)
		return
	}

	plaintext, token, err := h.tokens.Create(r.Context(), orgID, userID, name, scope)
	if err != nil {
		http.Error(w, "failed to create token", http.StatusInternalServerError)
		return
	}

	tokenList := h.tokenList(r, orgID)
	h.render(w, "settings-tokens-partial.html", map[string]any{
		"Tokens":    tokenList,
		"NewToken":  token,
		"Plaintext": plaintext,
	})
}

func (h *Handler) RevokeToken(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	tokenID, ok := pathUUID(w, r, "tokenID")
	if !ok {
		return
	}

	actorID := service.UserIDFromContext(r.Context())
	if err := h.tokens.Revoke(r.Context(), orgID, tokenID, actorID, service.RoleFromContext(r.Context())); err != nil {
		serviceError(w, err, "failed to revoke token")
		return
	}

	tokenList := h.tokenList(r, orgID)
	h.render(w, "settings-tokens-partial.html", map[string]any{
		"Tokens": tokenList,
		// Only shown once, immediately after creation.
		"Plaintext": "",
	})
}

func (h *Handler) CreateMember(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())

	if !parseForm(w, r) {
		return
	}

	username := r.FormValue("username")
	name := r.FormValue("name")
	email := r.FormValue("email")
	password := r.FormValue("password")
	role := r.FormValue("role")
	if role != "admin" && role != "member" {
		role = "member"
	}

	if username == "" || name == "" || email == "" || password == "" {
		http.Error(w, "all fields are required", http.StatusBadRequest)
		return
	}

	if _, err := h.auth.CreateLocalUser(r.Context(), orgID, username, name, email, password, role); err != nil {
		// A duplicate is the admin mistyping, not a server fault — re-render the
		// panel with the reason on it rather than replacing the page with a bare
		// 500. Anything else is genuinely unexpected and stays a 500 with the
		// detail in the log, never in the response.
		if errors.Is(err, service.ErrUserExists) {
			h.renderMembers(w, r, err.Error(), "")
			return
		}
		if errors.Is(err, service.ErrInvalidInput) {
			h.renderMembers(w, r, inputMessage(err), "")
			return
		}
		slog.Error("create member", "org_id", orgID, "err", err)
		http.Error(w, "failed to create user", http.StatusInternalServerError)
		return
	}

	h.renderMembers(w, r, "", "")
}

// inputMessage is the user-facing text of a service.ErrInvalidInput error: the
// reason without the sentinel's "invalid input: " prefix, capitalised.
func inputMessage(err error) string {
	msg := strings.TrimPrefix(err.Error(), service.ErrInvalidInput.Error()+": ")
	if msg == "" {
		return msg
	}
	return strings.ToUpper(msg[:1]) + msg[1:] + "."
}

// renderMembers re-renders the members panel with an error or a confirmation
// (either may be empty). Every render of this partial goes through here so the
// data contract stays total — it runs under missingkey=error, where a forgotten
// key is a 500 rather than a blank.
func (h *Handler) renderMembers(w http.ResponseWriter, r *http.Request, errMsg, notice string) {
	orgID := service.OrgIDFromContext(r.Context())
	members, _ := h.tokens.ListMembers(r.Context(), orgID)
	h.render(w, "settings-members-partial.html", map[string]any{
		"Members":     members,
		"CurrentUser": h.auth.GetCurrentUser(r.Context()),
		"Error":       errMsg,
		"Notice":      notice,
	})
}

func (h *Handler) UpdateMemberRole(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())

	targetID, ok := pathUUID(w, r, "userID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}

	if err := h.tokens.UpdateRole(r.Context(), orgID, targetID, r.FormValue("role")); err != nil {
		serviceError(w, err, "failed to update role")
		return
	}

	h.renderMembers(w, r, "", "")
}

// SetMemberPassword lets an admin set a member's password, for someone who has
// forgotten theirs or whose password leaked. The member is signed out
// everywhere.
func (h *Handler) SetMemberPassword(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())

	targetID, ok := pathUUID(w, r, "userID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}

	if err := h.auth.AdminSetPassword(r.Context(), orgID, targetID, r.FormValue("password")); err != nil {
		if errors.Is(err, service.ErrInvalidInput) {
			h.renderMembers(w, r, inputMessage(err), "")
			return
		}
		serviceError(w, err, "failed to set password")
		return
	}
	slog.Info("member password set by admin",
		"org_id", orgID,
		"user_id", targetID,
		"actor_id", service.UserIDFromContext(r.Context()),
	)

	h.renderMembers(w, r, "", "Password set. The member has been signed out everywhere.")
}

// SetMemberActive deactivates or reactivates a member; the form field "active"
// is "true" or "false".
func (h *Handler) SetMemberActive(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())

	targetID, ok := pathUUID(w, r, "userID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	var active bool
	switch r.FormValue("active") {
	case "true":
		active = true
	case "false":
		active = false
	default:
		http.Error(w, "active must be true or false", http.StatusBadRequest)
		return
	}

	if err := h.auth.SetMemberActive(r.Context(), orgID, actorID, targetID, active); err != nil {
		if errors.Is(err, service.ErrInvalidInput) {
			h.renderMembers(w, r, inputMessage(err), "")
			return
		}
		serviceError(w, err, "failed to update member")
		return
	}
	slog.Info("member active state changed",
		"org_id", orgID,
		"user_id", targetID,
		"actor_id", actorID,
		"active", active,
	)

	notice := "Member deactivated. Their sessions and API tokens have been revoked."
	if active {
		notice = "Member reactivated."
	}
	h.renderMembers(w, r, "", notice)
}
