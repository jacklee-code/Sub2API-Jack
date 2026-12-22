# Upstream v0.2.32 needs manual integration

Target commit: `998890b2d8841464191cea06a297b27d39adb2f6`

Conflicting paths:

```
backend/cmd/server/wire.go
backend/cmd/server/wire_gen.go
backend/internal/handler/admin/openai_oauth_handler_reset_quota_test.go
backend/internal/handler/openai_gateway_handler.go
backend/internal/service/billing_inflight_reservation.go
backend/internal/service/openai_gateway_messages_chat_fallback.go
backend/internal/service/openai_gateway_usage.go
backend/internal/service/openai_quota_service.go
backend/internal/service/update_service.go
frontend/src/components/account/AccountStatusIndicator.vue
frontend/src/components/account/__tests__/EditAccountModal.spec.ts
```

Merge the target, remove this file, update upstream.json and rerun Jack checks.
