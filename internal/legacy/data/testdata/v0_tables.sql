-- The old system's tables this package reads, as its Migrate leaves them
-- (pg_dump --schema-only of a database the old server at main 9fe5a2d
-- migrated), keys and indexes left out.
CREATE SEQUENCE conversation_import_receipts_id_seq;
CREATE SEQUENCE context_manifest_id_seq;
CREATE SEQUENCE context_artifacts_id_seq;
CREATE SEQUENCE usage_events_id_seq;
CREATE SEQUENCE messages_id_seq;
CREATE TABLE session_trees (
    id character varying NOT NULL,
    user_id character varying DEFAULT ''::character varying NOT NULL,
    pinned boolean DEFAULT false NOT NULL,
    deleted_at timestamp with time zone,
    title character varying,
    cross_session_auth boolean DEFAULT false NOT NULL,
    focused_environment_id character varying DEFAULT ''::character varying NOT NULL,
    mounted_machine_id character varying DEFAULT ''::character varying NOT NULL,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    activity_version bigint DEFAULT 0 NOT NULL
);
CREATE TABLE sessions (
    id character varying NOT NULL,
    tree_id character varying NOT NULL,
    parent_message_id bigint,
    message_count bigint DEFAULT 0 NOT NULL,
    pinned boolean DEFAULT false NOT NULL,
    marked_unread boolean DEFAULT false NOT NULL,
    focused_environment_id character varying DEFAULT ''::character varying NOT NULL,
    mounted_machine_id character varying DEFAULT ''::character varying NOT NULL,
    memory_source_id character varying DEFAULT (gen_random_uuid())::text NOT NULL,
    memory_mode character varying DEFAULT 'enabled'::character varying NOT NULL,
    memory_context jsonb,
    origin_kind character varying DEFAULT 'user'::character varying NOT NULL,
    parent_tree_id character varying DEFAULT ''::character varying NOT NULL,
    parent_session_id character varying DEFAULT ''::character varying NOT NULL,
    root_tree_id character varying DEFAULT ''::character varying NOT NULL,
    spawn_depth bigint DEFAULT 0 NOT NULL,
    spawned_by_tool_call_id character varying DEFAULT ''::character varying NOT NULL,
    spawned_by_agent_id character varying DEFAULT ''::character varying NOT NULL,
    spawned_by_agent_name character varying DEFAULT ''::character varying NOT NULL,
    spawn_task character varying DEFAULT ''::character varying NOT NULL,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);
CREATE TABLE messages (
    id bigint NOT NULL,
    session_id character varying NOT NULL,
    parent_id bigint,
    role character varying NOT NULL,
    model character varying,
    mode character varying,
    agent_id character varying,
    message_data jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);
CREATE TABLE agents (
    id character varying NOT NULL,
    name character varying NOT NULL,
    created_by character varying DEFAULT ''::character varying NOT NULL,
    description character varying,
    system_prompt character varying NOT NULL,
    model character varying,
    thinking character varying,
    tools jsonb,
    skills jsonb,
    "position" bigint DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);
CREATE TABLE providers (
    id character varying NOT NULL,
    user_id character varying NOT NULL,
    name character varying NOT NULL,
    enabled boolean NOT NULL,
    execution_mode character varying DEFAULT 'server'::character varying NOT NULL,
    machine_id character varying DEFAULT ''::character varying NOT NULL,
    inline_images boolean DEFAULT false NOT NULL,
    base_url character varying DEFAULT ''::character varying NOT NULL,
    supported_formats jsonb NOT NULL,
    endpoints jsonb DEFAULT '{}'::jsonb NOT NULL,
    "position" bigint DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    CONSTRAINT chk_providers_execution_mode CHECK (((execution_mode)::text = ANY ((ARRAY['server'::character varying, 'client'::character varying, 'machine'::character varying])::text[])))
);
CREATE TABLE provider_api_keys (
    user_id character varying NOT NULL,
    provider_id character varying NOT NULL,
    encrypted_key bytea NOT NULL,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);
CREATE TABLE provider_model_bindings (
    user_id character varying NOT NULL,
    provider_id character varying NOT NULL,
    model_id character varying NOT NULL,
    override_api_id character varying DEFAULT ''::character varying NOT NULL,
    supported_formats jsonb NOT NULL
);
CREATE TABLE user_model_catalogs (
    user_id character varying NOT NULL,
    models jsonb NOT NULL,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);
CREATE TABLE user_preferences (
    user_id character varying NOT NULL,
    prefs jsonb DEFAULT '{}'::jsonb NOT NULL,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);
CREATE TABLE usage_events (
    id bigint NOT NULL,
    user_id character varying NOT NULL,
    user_name character varying,
    model character varying NOT NULL,
    source character varying NOT NULL,
    provider_id character varying,
    prompt_tokens bigint DEFAULT 0 NOT NULL,
    completion_tokens bigint DEFAULT 0 NOT NULL,
    cached_tokens bigint DEFAULT 0 NOT NULL,
    cache_write_tokens bigint DEFAULT 0 NOT NULL,
    total_tokens bigint DEFAULT 0 NOT NULL,
    credits bigint DEFAULT 0 NOT NULL,
    latency_ms bigint DEFAULT 0 NOT NULL,
    success boolean NOT NULL,
    agent_name character varying,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);
CREATE TABLE channel_credits (
    provider_id text NOT NULL,
    user_id text NOT NULL,
    balance bigint NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE user_channel_positions (
    user_id text NOT NULL,
    provider_id text NOT NULL,
    "position" integer NOT NULL
);
CREATE TABLE memory_stage1_outputs (
    user_id text NOT NULL,
    thread_id text NOT NULL,
    source_updated_at bigint NOT NULL,
    raw_memory text NOT NULL,
    rollout_summary text NOT NULL,
    rollout_slug text,
    generated_at bigint NOT NULL,
    usage_count bigint,
    last_usage bigint,
    selected_for_phase2 bigint DEFAULT 0 NOT NULL,
    selected_for_phase2_source_updated_at bigint
);
CREATE TABLE memory_stage1_progress (
    user_id text NOT NULL,
    thread_id text NOT NULL,
    watermark bigint NOT NULL
);
CREATE TABLE memory_consolidation_progress (
    user_id text NOT NULL,
    max_thread_count bigint DEFAULT 0 NOT NULL,
    phase2_not_before bigint DEFAULT 0 NOT NULL
);
CREATE TABLE context_artifacts (
    id bigint NOT NULL,
    session_id character varying NOT NULL,
    kind character varying NOT NULL,
    message_data jsonb NOT NULL,
    coverage jsonb,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);
CREATE TABLE context_manifest (
    id bigint NOT NULL,
    session_id character varying NOT NULL,
    segments jsonb NOT NULL,
    high_water_message_id bigint NOT NULL,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);
CREATE TABLE conversation_import_receipts (
    id bigint NOT NULL,
    user_id character varying DEFAULT ''::character varying NOT NULL,
    source character varying NOT NULL,
    idempotency_key character varying NOT NULL,
    payload_hash character varying NOT NULL,
    tree_id character varying NOT NULL,
    session_id character varying NOT NULL,
    message_ids jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);
CREATE TABLE conversation_runs (
    run_id text NOT NULL,
    tree_id text NOT NULL,
    session_id text NOT NULL,
    status text DEFAULT 'running'::text NOT NULL,
    final_message_id bigint DEFAULT 0 NOT NULL,
    started_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    lease_until timestamp with time zone DEFAULT (now() + '00:00:45'::interval) NOT NULL,
    trigger text DEFAULT 'user'::text NOT NULL,
    run_config jsonb,
    stop jsonb,
    CONSTRAINT conversation_runs_status_check CHECK ((status = ANY (ARRAY['running'::text, 'succeeded'::text, 'failed'::text, 'cancelled'::text, 'interrupted'::text])))
);
CREATE TABLE conversation_run_reads (
    user_id text NOT NULL,
    run_id text NOT NULL,
    read_at timestamp with time zone DEFAULT now() NOT NULL
);
ALTER TABLE messages ALTER COLUMN id SET DEFAULT nextval('messages_id_seq');
ALTER TABLE usage_events ALTER COLUMN id SET DEFAULT nextval('usage_events_id_seq');
ALTER TABLE context_artifacts ALTER COLUMN id SET DEFAULT nextval('context_artifacts_id_seq');
ALTER TABLE context_manifest ALTER COLUMN id SET DEFAULT nextval('context_manifest_id_seq');
ALTER TABLE conversation_import_receipts ALTER COLUMN id SET DEFAULT nextval('conversation_import_receipts_id_seq');
