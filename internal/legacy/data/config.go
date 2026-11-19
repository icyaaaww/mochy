package data

import (
	"context"
	"encoding/json"

	"github.com/mochyai/mochy/internal/legacy/app"
)

// Agents reads thinking as text, so the boolean the column held before
// levels reads "true" or "false".
func (v *V0) Agents(ctx context.Context, user string) ([]app.Agent, error) {
	owner := "agents.created_by = ?"
	if !v.cols["agents.created_by"] {
		owner = "'' = ?"
	}
	thinking := "NULL"
	if v.cols["agents.thinking"] {
		thinking = "agents.thinking::text"
	}
	var out []app.Agent
	err := v.rows(ctx, func(scan func(...any) error) error {
		var a app.Agent
		var tools, skills *string
		if err := scan(&a.ID, &a.Name, &a.Description, &a.SystemPrompt, &a.Model, &a.Thinking, &tools, &skills, &a.Position); err != nil {
			return err
		}
		var err error
		if a.Tools, err = stringList(tools); err != nil {
			return err
		}
		a.Skills, err = stringList(skills)
		out = append(out, a)
		return err
	}, `SELECT agents.id, agents.name, COALESCE(agents.description, ''), agents.system_prompt, COALESCE(agents.model, ''), `+
		thinking+`, `+v.colNullText("agents", "tools")+`, `+v.colNullText("agents", "skills")+`, `+v.col("agents", "position", "0")+
		` FROM agents WHERE `+owner+` ORDER BY `+v.col("agents", "position", "0")+`, agents.created_at, agents.id`, user)
	return out, err
}

func (v *V0) Channels(ctx context.Context, user string) (app.Channels, error) {
	var c app.Channels
	err := v.rows(ctx, func(scan func(...any) error) error {
		var p app.Provider
		var formats, endpoints string
		if err := scan(&p.ID, &p.Name, &p.Enabled, &p.ExecutionMode, &p.MachineID, &p.InlineImages, &p.BaseURL, &formats,
			&endpoints, &p.Position, &p.SealedKey); err != nil {
			return err
		}
		p.Endpoints = json.RawMessage(endpoints)
		c.Providers = append(c.Providers, p)
		return json.Unmarshal([]byte(formats), &c.Providers[len(c.Providers)-1].Formats)
	}, `SELECT providers.id, providers.name, providers.enabled, `+v.col("providers", "execution_mode", "'server'")+`, `+
		v.col("providers", "machine_id", "''")+`, `+v.col("providers", "inline_images", "false")+`, providers.base_url,
	providers.supported_formats::text, (`+v.col("providers", "endpoints", "'{}'::jsonb")+`)::text, providers.position, k.encrypted_key
FROM providers LEFT JOIN provider_api_keys k ON k.user_id = providers.user_id AND k.provider_id = providers.id
WHERE providers.user_id = ? ORDER BY providers.position, providers.created_at, providers.id`, user)
	if err != nil {
		return c, err
	}
	err = v.rows(ctx, func(scan func(...any) error) error {
		var b app.Binding
		var formats string
		if err := scan(&b.Provider, &b.Model, &b.Override, &formats); err != nil {
			return err
		}
		c.Bindings = append(c.Bindings, b)
		return json.Unmarshal([]byte(formats), &c.Bindings[len(c.Bindings)-1].Formats)
	}, `SELECT provider_id, model_id, override_api_id, supported_formats::text FROM provider_model_bindings WHERE user_id = ?
ORDER BY provider_id, model_id, override_api_id`, user)
	if err != nil {
		return c, err
	}
	if err := v.one(ctx, &c.Catalog, `SELECT models::text FROM user_model_catalogs WHERE user_id = ?`, user); err != nil {
		return c, err
	}
	if v.has("user_channel_positions") {
		err = v.rows(ctx, func(scan func(...any) error) error {
			var p app.Position
			err := scan(&p.Provider, &p.Position)
			c.Positions = append(c.Positions, p)
			return err
		}, `SELECT provider_id, position FROM user_channel_positions WHERE user_id = ? ORDER BY position, provider_id`, user)
	}
	return c, err
}

// one reads a single JSON text column into dst; no row leaves it nil.
func (v *V0) one(ctx context.Context, dst *json.RawMessage, stmt string, args ...any) error {
	return v.rows(ctx, func(scan func(...any) error) error {
		var s string
		err := scan(&s)
		*dst = json.RawMessage(s)
		return err
	}, stmt, args...)
}

func (v *V0) Preferences(ctx context.Context, user string) (json.RawMessage, error) {
	var out json.RawMessage
	if !v.has("user_preferences") {
		return nil, nil
	}
	return out, v.one(ctx, &out, `SELECT prefs::text FROM user_preferences WHERE user_id = ?`, user)
}
