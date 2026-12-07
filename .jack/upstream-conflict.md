# Upstream v0.2.28 needs manual integration

Target commit: `aa5d53fe81509314f371d53e3b3aa6495ac88b00`

Conflicting paths:

```
backend/internal/handler/openai_chat_completions.go
backend/internal/handler/openai_gateway_handler.go
backend/internal/service/admin_account.go
backend/internal/service/billing_inflight_reservation.go
backend/internal/service/openai_gateway_upstream_errors.go
frontend/src/components/account/__tests__/EditAccountModal.spec.ts
```

Merge the target, remove this file, update upstream.json and rerun Jack checks.
