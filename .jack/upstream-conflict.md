# Upstream v0.2.30 needs manual integration

Target commit: `bbdd6de93857a7c3c1a678488f9a963ba4406896`

Conflicting paths:

```
backend/internal/handler/openai_gateway_handler.go
backend/internal/service/billing_inflight_reservation.go
backend/internal/service/openai_gateway_usage.go
```

Merge the target, remove this file, update upstream.json and rerun Jack checks.
