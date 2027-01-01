-- API client for the REST API E2E tests (`make e2e_api_seed`).
-- Its Basic auth header is E2E_API_HEADER in e2e/e2e.sh and e2e/e2e_api.sh.
-- Safe to run more than once.
INSERT INTO api_clients (created_at, updated_at, created_by_id, client_id, client_secret, scope)
SELECT CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 'e2e-api', 'e2e-api', '$2y$10$.Qp5rC5CVatOexCAW5atju5KILAM.ZK/ZYgvBF6yhmGa6QZVpMAZi', 'guild:e2e-api'
WHERE NOT EXISTS (SELECT 1 FROM api_clients WHERE client_id = 'e2e-api' AND deleted_at IS NULL);
