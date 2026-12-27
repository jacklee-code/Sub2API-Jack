# Upstream v0.2.33 needs manual integration

Target commit: `efc24fdc0bc22376cb0c5652960c4637269155b9`

Conflicting paths:

```
backend/internal/handler/openai_chat_completions.go
backend/internal/handler/openai_gateway_handler.go
backend/internal/handler/openai_images.go
frontend/pnpm-lock.yaml
```

Merge the target, remove this file, update upstream.json and rerun Jack checks.
