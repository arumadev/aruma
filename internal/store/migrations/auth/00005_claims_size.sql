-- +goose Up

-- Firebase bounds custom claims at 1000 bytes of the JSON the caller sends, which Auth checks. The
-- constraint measured jsonb's own text, which is longer (a space after each colon and comma, 1e300
-- as 301 digits), so claims within the limit failed. 64 KiB is above what 1000 bytes become.
ALTER TABLE auth.users DROP CONSTRAINT users_custom_claims_check;
ALTER TABLE auth.users ADD CONSTRAINT users_custom_claims_check
    CHECK (custom_claims IS NULL OR octet_length(custom_claims::text) <= 65536) NOT VALID;

-- +goose Down

ALTER TABLE auth.users DROP CONSTRAINT users_custom_claims_check;
ALTER TABLE auth.users ADD CONSTRAINT users_custom_claims_check
    CHECK (custom_claims IS NULL OR octet_length(custom_claims::text) <= 1000) NOT VALID;
