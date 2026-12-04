package main

import (
	"context"
	"regexp"
	"slices"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"ghostman/internal/api"
	"ghostman/internal/engine"
	"ghostman/internal/envs"
	"ghostman/internal/mcp"
)

// Agent tools: environments and variables. Secret values never leave the
// machine and never reach the agent: list_environments shows a secret's key
// only, and set_variable writes a secret value to local storage (internal/envs,
// as the UI and gm.environment.set do).

type envVarOut struct {
	Key      string `json:"key"`
	Secret   bool   `json:"secret"`
	Value    string `json:"value,omitempty"` // regular variables only
	HasValue bool   `json:"has_value"`       // a secret: set on this machine
}

type envOut struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Active    bool        `json:"active"`
	Variables []envVarOut `json:"variables"`
}

type nameIn struct {
	Name string `json:"name" jsonschema:"the name"`
}

type renameIn struct {
	ID   string `json:"id" jsonschema:"the id"`
	Name string `json:"name" jsonschema:"the new name"`
}

type activeEnvIn struct {
	ID string `json:"id,omitempty" jsonschema:"the environment to make active; omit or \"\" for no environment"`
}

type setVariableIn struct {
	EnvironmentID string `json:"environment_id" jsonschema:"the environment's id"`
	Key           string `json:"key" jsonschema:"the variable's key (case-sensitive; may not start with $)"`
	Value         string `json:"value" jsonschema:"the value; a secret's value is stored only on this machine"`
	Secret        *bool  `json:"secret,omitempty" jsonschema:"only for a NEW variable: true makes it a secret (default false). An existing variable keeps its type."`
}

type envKeyIn struct {
	EnvironmentID string `json:"environment_id" jsonschema:"the environment's id"`
	Key           string `json:"key" jsonschema:"the variable's key"`
}

type reorderVarsIn struct {
	EnvironmentID string   `json:"environment_id" jsonschema:"the environment's id"`
	Keys          []string `json:"keys" jsonschema:"the variable keys in the new order; keys left out keep their relative order after these"`
}

type missingIn struct {
	EnvironmentID string `json:"environment_id,omitempty" jsonschema:"the environment to check; omit for the active one"`
	FolderID      string `json:"folder_id,omitempty" jsonschema:"limit to this folder (its scripts and settings and everything inside); omit for the whole project"`
	RequestID     string `json:"request_id,omitempty" jsonschema:"limit to this request; omit for the whole project"`
}

type addMissingIn struct {
	EnvironmentID string `json:"environment_id" jsonschema:"the environment to add them to"`
	FolderID      string `json:"folder_id,omitempty" jsonschema:"limit to this folder; omit for the whole project"`
	RequestID     string `json:"request_id,omitempty" jsonschema:"limit to this request; omit for the whole project"`
}

// projectEnv checks envID is one of the open project's environments.
func (a *App) projectEnv(envID string) (string, error) {
	pid, err := a.agentProject()
	if err != nil {
		return "", err
	}
	if err := required("environment_id", envID); err != nil {
		return "", err
	}
	ec := a.GetEnvContext(pid)
	if ec.Error != nil {
		return "", agentErr(ec.Error)
	}
	for _, e := range ec.Data.Environments {
		if e.ID == envID {
			return pid, nil
		}
	}
	return "", mcp.Fail("environment not found in the open project — list_environments shows them")
}

func (a *App) addEnvTools(s *sdk.Server) {
	mcp.Add(s, "list_environments", "List the open project's environments and their variables, and which one is active. Secret variables show their key, secret: true and whether this machine has a value — never the value.",
		func(context.Context, noInput) (any, error) {
			pid, err := a.agentProject()
			if err != nil {
				return nil, err
			}
			ec := a.GetEnvContext(pid)
			if ec.Error != nil {
				return nil, agentErr(ec.Error)
			}
			out := []envOut{}
			for _, e := range ec.Data.Environments {
				vs := a.ListVariables(e.ID)
				if vs.Error != nil {
					return nil, agentErr(vs.Error)
				}
				o := envOut{ID: e.ID, Name: e.Name, Active: e.ID == ec.Data.ActiveID, Variables: []envVarOut{}}
				for _, v := range vs.Data {
					ov := envVarOut{Key: v.Key, Secret: v.Type == api.VarSecret, HasValue: v.HasValue}
					if !ov.Secret {
						ov.Value = v.Value
					}
					o.Variables = append(o.Variables, ov)
				}
				out = append(out, o)
			}
			return map[string]any{"environments": out, "active_id": ec.Data.ActiveID}, nil
		})

	mcp.Add(s, "create_environment", "Create an environment in the open project (no variables yet).",
		func(_ context.Context, in nameIn) (any, error) {
			pid, err := a.agentProject()
			if err != nil {
				return nil, err
			}
			if err := required("name", in.Name); err != nil {
				return nil, err
			}
			r := a.CreateEnvironment(pid, in.Name)
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"envs"}})
			return map[string]any{"id": r.Data.ID, "name": r.Data.Name}, nil
		})

	mcp.Add(s, "update_environment", "Rename an environment.",
		func(_ context.Context, in renameIn) (any, error) {
			if _, err := a.projectEnv(in.ID); err != nil {
				return nil, err
			}
			r := a.RenameEnvironment(in.ID, in.Name)
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"envs"}})
			return map[string]any{"id": r.Data.ID, "name": r.Data.Name}, nil
		})

	mcp.Add(s, "delete_environment", "Delete an environment and all its variables (and this machine's secret values for it). Immediate and permanent for the whole team (no confirmation step) — ask the user before calling this.",
		func(_ context.Context, in idIn) (any, error) {
			pid, err := a.projectEnv(in.ID)
			if err != nil {
				return nil, err
			}
			if r := a.DeleteEnvironment(pid, in.ID); r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"envs"}, DeletedIDs: []string{in.ID}})
			return map[string]any{"deleted": in.ID}, nil
		})

	mcp.Add(s, "set_active_environment", "Choose the environment whose variables {{resolve}} when requests are sent (this machine only; the app's environment switcher follows). Omit id for no environment.",
		func(_ context.Context, in activeEnvIn) (any, error) {
			pid, err := a.agentProject()
			if err != nil {
				return nil, err
			}
			if in.ID != "" {
				if _, err := a.projectEnv(in.ID); err != nil {
					return nil, err
				}
			}
			r := a.SetActiveEnvironment(pid, in.ID)
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"envs"}})
			return map[string]any{"active_id": r.Data.ActiveID, "active_name": r.Data.ActiveName}, nil
		})

	mcp.Add(s, "set_variable", "Create a variable or change its value. A secret's value is stored only on this machine (never on the team's server); a regular value is synced to the team. An existing variable keeps its type.",
		func(_ context.Context, in setVariableIn) (any, error) {
			if _, err := a.projectEnv(in.EnvironmentID); err != nil {
				return nil, err
			}
			if err := required("key", in.Key); err != nil {
				return nil, err
			}
			vs := a.ListVariables(in.EnvironmentID)
			if vs.Error != nil {
				return nil, agentErr(vs.Error)
			}
			defer a.agentChanged(AgentChange{Kinds: []string{"envs"}})
			for _, v := range vs.Data {
				if v.Key != in.Key {
					continue
				}
				isSecret := v.Type == api.VarSecret
				if in.Secret != nil && *in.Secret != isSecret {
					return nil, mcp.Fail("the variable " + in.Key + " already exists as " + v.Type +
						" — its type can only be changed in the app; omit secret to just set its value")
				}
				if r := a.SetVariableValue(in.EnvironmentID, v.ID, in.Value); r.Error != nil {
					return nil, agentErr(r.Error)
				}
				return map[string]any{"key": in.Key, "secret": isSecret, "created": false}, nil
			}
			typ := api.VarRegular
			if in.Secret != nil && *in.Secret {
				typ = api.VarSecret
			}
			if r := a.CreateVariableWithValue(in.EnvironmentID, in.Key, typ, in.Value); r.Error != nil {
				return nil, agentErr(r.Error)
			}
			return map[string]any{"key": in.Key, "secret": typ == api.VarSecret, "created": true}, nil
		})

	mcp.Add(s, "delete_variable", "Delete a variable from an environment. Immediate and permanent for the whole team (no confirmation step) — ask the user before calling this.",
		func(_ context.Context, in envKeyIn) (any, error) {
			if _, err := a.projectEnv(in.EnvironmentID); err != nil {
				return nil, err
			}
			vs := a.ListVariables(in.EnvironmentID)
			if vs.Error != nil {
				return nil, agentErr(vs.Error)
			}
			i := slices.IndexFunc(vs.Data, func(v envs.VariableView) bool { return v.Key == in.Key })
			if i < 0 {
				return nil, mcp.Fail("no variable " + in.Key + " in that environment")
			}
			if r := a.DeleteVariable(vs.Data[i].ID); r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"envs"}})
			return map[string]any{"deleted": in.Key}, nil
		})

	mcp.Add(s, "reorder_variables", "Reorder an environment's variables (the table order in the app).",
		func(_ context.Context, in reorderVarsIn) (any, error) {
			if _, err := a.projectEnv(in.EnvironmentID); err != nil {
				return nil, err
			}
			vs := a.ListVariables(in.EnvironmentID)
			if vs.Error != nil {
				return nil, agentErr(vs.Error)
			}
			ids, seen := []string{}, map[string]bool{}
			for _, k := range in.Keys {
				i := slices.IndexFunc(vs.Data, func(v envs.VariableView) bool { return v.Key == k })
				if i < 0 {
					return nil, mcp.Fail("no variable " + k + " in that environment")
				}
				if !seen[k] {
					seen[k] = true
					ids = append(ids, vs.Data[i].ID)
				}
			}
			for _, v := range vs.Data {
				if !seen[v.Key] {
					ids = append(ids, v.ID)
				}
			}
			if r := a.ReorderVariables(in.EnvironmentID, ids); r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"envs"}})
			return map[string]any{"reordered": len(ids)}, nil
		})

	mcp.Add(s, "find_missing_variables", "List the {{variables}} used in the project (or a folder / request) that the environment does not define — the app's \"Add missing variables\" detection (urls, rows, bodies, auth fields, and gm.environment.get/set/unset keys in scripts).",
		func(_ context.Context, in missingIn) (any, error) {
			envID, keys, err := a.agentMissing(in.EnvironmentID, in.FolderID, in.RequestID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"environment_id": envID, "missing": keys}, nil
		})

	mcp.Add(s, "add_missing_variables", "Create every missing variable (find_missing_variables) in the environment as a regular variable with an empty value — the app's \"Add missing variables\" action. Returns the keys created and any that failed.",
		func(_ context.Context, in addMissingIn) (any, error) {
			if err := required("environment_id", in.EnvironmentID); err != nil {
				return nil, err
			}
			envID, keys, err := a.agentMissing(in.EnvironmentID, in.FolderID, in.RequestID)
			if err != nil {
				return nil, err
			}
			if len(keys) == 0 {
				return map[string]any{"created": []string{}, "failed": []MissingFailure{}}, nil
			}
			r := a.CreateMissingVariables(envID, keys)
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"envs"}})
			return map[string]any{"created": r.Data.Created, "failed": r.Data.Failed}, nil
		})
}

// agentMissing is MissingVariables (the button: the server's project-wide key
// list minus the env's keys), optionally narrowed to the keys a folder subtree
// or one request actually mentions.
func (a *App) agentMissing(envID, folderID, requestID string) (string, []string, error) {
	pid, err := a.agentProject()
	if err != nil {
		return "", nil, err
	}
	if envID == "" {
		ec := a.GetEnvContext(pid)
		if ec.Error != nil {
			return "", nil, agentErr(ec.Error)
		}
		if ec.Data.ActiveID == "" {
			return "", nil, mcp.Fail("no environment is active — pass environment_id, or set_active_environment first")
		}
		envID = ec.Data.ActiveID
	} else if _, err := a.projectEnv(envID); err != nil {
		return "", nil, err
	}
	if folderID != "" && requestID != "" {
		return "", nil, mcp.Fail("give folder_id or request_id, not both")
	}
	m := a.MissingVariables(pid, envID)
	if m.Error != nil {
		return "", nil, agentErr(m.Error)
	}
	if folderID == "" && requestID == "" {
		return envID, m.Data, nil
	}
	used, err := a.scopeKeys(folderID, requestID)
	if err != nil {
		return "", nil, err
	}
	out := []string{}
	for _, k := range m.Data {
		if used[k] {
			out = append(out, k)
		}
	}
	return envID, out, nil
}

var gmEnvKey = regexp.MustCompile(`gm\.environment\.(?:get|set|unset)\(\s*(['"` + "`" + `])([^'"` + "`" + `]+)['"` + "`" + `]`)

// scopeKeys are the keys a folder subtree / one request mentions: {{key}} tokens
// in its texts and gm.environment literals in its scripts.
func (a *App) scopeKeys(folderID, requestID string) (map[string]bool, error) {
	keys := map[string]bool{}
	add := func(texts ...string) {
		for _, t := range texts {
			for _, tok := range engine.FindTokens(t) {
				keys[tok.Key] = true
			}
		}
	}
	addScripts := func(scripts ...string) {
		for _, s := range scripts {
			for _, m := range gmEnvKey.FindAllStringSubmatch(s, -1) {
				keys[m[2]] = true
			}
		}
	}
	addAuth := func(au api.Auth) {
		add(au.BearerToken, au.BasicUsername, au.BasicPassword, au.APIKeyName, au.APIKeyValue, au.JWTSecret, au.JWTPayload)
	}
	addRequest := func(id string) error {
		r, _, err := a.requestInProject(id)
		if err != nil {
			return err
		}
		add(r.URL, r.Body.Content)
		for _, kv := range slices.Concat(r.Headers, r.QueryParams, r.Body.Fields) {
			add(kv.Key, kv.Value)
		}
		for _, p := range r.Body.Parts {
			add(p.Key, p.Value)
		}
		addAuth(r.Auth)
		addScripts(r.PreScript, r.PostScript)
		return nil
	}
	if requestID != "" {
		return keys, addRequest(requestID)
	}
	t, err := a.loadTree()
	if err != nil {
		return nil, err
	}
	f, ok := t.folder(folderID)
	if !ok {
		return nil, errNotInProject
	}
	addAuth(f.Auth)
	addScripts(f.PreScript, f.PostScript)
	for _, id := range t.inside(folderID) {
		if sub, ok := t.folder(id); ok {
			addAuth(sub.Auth)
			addScripts(sub.PreScript, sub.PostScript)
			continue
		}
		if err := addRequest(id); err != nil {
			return nil, err
		}
	}
	return keys, nil
}
