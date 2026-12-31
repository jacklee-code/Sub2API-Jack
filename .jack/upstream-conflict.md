# Upstream v0.2.34 needs manual integration

Target commit: `73c6954c498473e98a166d2143d5653dae8458d3`

Conflicting paths:

```
backend/internal/handler/openai_chat_completions.go
backend/internal/handler/openai_gateway_handler.go
backend/internal/handler/openai_images.go
frontend/pnpm-lock.yaml
```

Merge the target, remove this file, update upstream.json and rerun Jack checks.
