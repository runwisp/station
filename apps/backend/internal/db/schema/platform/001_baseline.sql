-- Platform schema: users, sessions, organizations and everything else that is
-- not scoped to one org. Lives in the `platform` schema; org data lives in the
-- shared, org_id-keyed tables of the `org` schema (../org).
--
-- Timestamps are epoch milliseconds (BIGINT) throughout.
-- +goose Up
-- oidc_issuer/oidc_subject link an account to its identity at the single
-- sign-on provider: the first sign-in matches by email and records them,
-- later ones match by subject, so an email changed at the provider still
-- finds the account. NULL for accounts never signed in that way (NULLs don't
-- collide in the unique index).
-- last_active_org_id: the org the user last switched to, opened again at
-- their next sign-in. No foreign key: a deleted org is skipped at sign-in.
-- oidc_checked_at: when the provider last vouched for the user (a sign-in, or
-- a session it renewed); NULL once it refused to renew one. While single
-- sign-on is on, the API tokens a linked user created work only within
-- RUNWISP_OIDC_API_TOKEN_DAYS of that time, so offboarding someone at the
-- provider also ends their tokens.
CREATE TABLE users (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL,
    email TEXT NOT NULL UNIQUE,
    image TEXT,
    password_hash TEXT,
    email_verified_at BIGINT,
    created_at BIGINT NOT NULL DEFAULT ((extract(epoch FROM clock_timestamp()) * 1000)::bigint),
    updated_at BIGINT NOT NULL DEFAULT ((extract(epoch FROM clock_timestamp()) * 1000)::bigint),
    oidc_issuer TEXT,
    oidc_subject TEXT,
    last_active_org_id TEXT,
    oidc_checked_at BIGINT
);

CREATE UNIQUE INDEX users_oidc_identity_idx ON users (oidc_issuer, oidc_subject);
-- The operator's user list pages by keyset in sign-up order.
CREATE INDEX users_created_at_id_idx ON users (created_at, id);

-- id and token both hold the SHA-256 of the session token (the raw token is
-- never stored); updated_at doubles as the sliding "last seen" time.
-- oidc_revalidate_at is when a session started by single sign-on is next
-- checked with the provider (NULL for password sessions); oidc_refresh_token
-- is the provider's refresh token, encrypted, or NULL when the provider gave
-- none (the session then ends at oidc_revalidate_at).
CREATE TABLE sessions (
    id TEXT PRIMARY KEY NOT NULL,
    expires_at BIGINT NOT NULL,
    token TEXT NOT NULL UNIQUE,
    ip_address TEXT,
    user_agent TEXT,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    active_org_id TEXT,
    permissions TEXT,
    created_at BIGINT NOT NULL DEFAULT ((extract(epoch FROM clock_timestamp()) * 1000)::bigint),
    updated_at BIGINT NOT NULL DEFAULT ((extract(epoch FROM clock_timestamp()) * 1000)::bigint),
    oidc_refresh_token TEXT,
    oidc_revalidate_at BIGINT
);

CREATE INDEX sessions_user_id_idx ON sessions (user_id);

-- value holds the SHA-256 (hex) of the emailed token, never the token itself.
CREATE TABLE verifications (
    id TEXT PRIMARY KEY NOT NULL,
    identifier TEXT NOT NULL,
    value TEXT NOT NULL,
    expires_at BIGINT NOT NULL,
    created_at BIGINT NOT NULL DEFAULT ((extract(epoch FROM clock_timestamp()) * 1000)::bigint),
    updated_at BIGINT NOT NULL DEFAULT ((extract(epoch FROM clock_timestamp()) * 1000)::bigint)
);

CREATE INDEX verifications_identifier_idx ON verifications (identifier);

-- name is a display name: two orgs may share one (the slug-derived id stays
-- unique and identifies the org).
-- status: CreateOrg writes the row 'provisioning' and flips it to 'active'
-- only after provisioning and the seed succeed, so a crash mid-way leaves a
-- row that listings hide and a retry completes.
-- created_at: set by InsertOrganization, for the operator's instance overview.
CREATE TABLE organizations (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL,
    updated_at BIGINT NOT NULL DEFAULT ((extract(epoch FROM clock_timestamp()) * 1000)::bigint),
    status TEXT NOT NULL DEFAULT 'active',
    created_at BIGINT
);

CREATE INDEX organizations_status_idx ON organizations (status);
-- The operator's org list pages active orgs by keyset in name order.
CREATE INDEX organizations_active_name_id_idx ON organizations (name, id) WHERE status = 'active';

-- invited_name: the display name the inviter typed for a pending invite,
-- shown until the invitee accepts and a user record takes over.
-- invited_by: the user who sent a pending invite, so the invite page can say
-- who invited the invitee. No foreign key: a deleted inviter only drops the
-- name from the page.
CREATE TABLE members (
    id TEXT PRIMARY KEY NOT NULL,
    org_id TEXT NOT NULL REFERENCES organizations(id),
    user_id TEXT REFERENCES users(id),
    invited_email TEXT,
    roles TEXT NOT NULL DEFAULT '[]',
    permissions TEXT NOT NULL DEFAULT '[]',
    status TEXT NOT NULL DEFAULT 'active',
    updated_at BIGINT NOT NULL DEFAULT ((extract(epoch FROM clock_timestamp()) * 1000)::bigint),
    invited_name TEXT,
    invited_by TEXT
);

CREATE INDEX members_user_id_idx ON members (user_id);
CREATE UNIQUE INDEX members_org_id_invited_email_idx ON members (org_id, invited_email);
CREATE UNIQUE INDEX members_org_id_user_id_idx ON members (org_id, user_id);
-- The members list pages by keyset in id order within an org, and a user's
-- own invites by id within their address.
CREATE INDEX members_org_id_id_idx ON members (org_id, id);
CREATE INDEX members_invited_email_id_idx ON members (invited_email, id);

CREATE TABLE roles (
    id TEXT PRIMARY KEY NOT NULL,
    org_id TEXT NOT NULL REFERENCES organizations(id),
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    permissions TEXT NOT NULL DEFAULT '[]',
    updated_at BIGINT NOT NULL DEFAULT ((extract(epoch FROM clock_timestamp()) * 1000)::bigint)
);

CREATE UNIQUE INDEX roles_org_id_name_idx ON roles (org_id, name);

-- This installation's random ID, read by the anonymous telemetry ping. The
-- CHECK pins the table to one row, so concurrent first callers all converge
-- on whichever insert won.
-- dash_url: the dashboard origin the operator last signed in through, used
-- for links in emails and notifications when RUNWISP_DASH_URL is unset;
-- '' = not yet seen.
-- operator_user_id: the account that claimed the setup (the first account).
-- Only the operator's sign-ins teach dash_url, so an owner of some other org
-- can't point every org's email links at their own host. NULL once that
-- account is deleted; RUNWISP_DASH_URL then pins the URL.
-- license_key: the key set from the dashboard (RUNWISP_LICENSE_KEY overrides
-- it); license_lease: the lease the license server signed for it, kept so a
-- restart while the server is unreachable keeps the license; license_error:
-- the last renewal failure, NULL after a success.
CREATE TABLE installation (
    singleton BIGINT PRIMARY KEY NOT NULL CHECK (singleton = 1),
    id TEXT NOT NULL,
    created_at BIGINT NOT NULL DEFAULT ((extract(epoch FROM clock_timestamp()) * 1000)::bigint),
    dash_url TEXT NOT NULL DEFAULT '',
    operator_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    license_key TEXT,
    license_lease TEXT,
    license_renewed_at BIGINT,
    license_error TEXT
);

-- Org-scoped API tokens (remote trigger from CI/scripts). In the platform
-- schema because the auth middleware resolves a bearer token before any org
-- is known. Only the SHA-256 of the token is stored; hint is the last 6
-- chars. permissions is a JSON array fixed at creation; expires_at NULL =
-- never.
CREATE TABLE api_tokens (
    id TEXT PRIMARY KEY NOT NULL,
    org_id TEXT NOT NULL REFERENCES organizations(id),
    name TEXT NOT NULL,
    hash TEXT NOT NULL UNIQUE,
    hint TEXT NOT NULL,
    created_by TEXT NOT NULL REFERENCES users(id),
    permissions TEXT NOT NULL DEFAULT '[]',
    created_at BIGINT NOT NULL DEFAULT ((extract(epoch FROM clock_timestamp()) * 1000)::bigint),
    last_used_at BIGINT,
    expires_at BIGINT
);

-- The token list pages by keyset in id (creation) order within an org.
CREATE INDEX api_tokens_org_id_id_idx ON api_tokens (org_id, id);

-- Single-instance lease: the running station holds this row and renews it.
-- A second station against the same database refuses to start while the
-- lease is live, so two processes never dispatch the same executions.
CREATE TABLE instance_lease (
    singleton BIGINT PRIMARY KEY NOT NULL CHECK (singleton = 1),
    holder TEXT NOT NULL,
    expires_at BIGINT NOT NULL
);

-- The license meter (scheduler/licensing): one row per hour, the number of
-- daemons connected across the whole installation when the hour was sampled.
-- Keeps 30 days and is disposable: losing rows only makes the meter more
-- lenient.
CREATE TABLE license_samples (
    hour BIGINT PRIMARY KEY NOT NULL,
    machines INTEGER NOT NULL
);
