# Upstream v0.2.35 needs manual integration

Target commit: `ec1dc65149d03e2d202f1f889051b97a736965c6`

Conflicting paths:

```
backend/internal/handler/openai_chat_completions.go
backend/internal/handler/openai_gateway_handler.go
backend/internal/handler/openai_images.go
backend/internal/service/admin_account.go
frontend/pnpm-lock.yaml
```

Merge the target, remove this file, update upstream.json and rerun Jack checks.
