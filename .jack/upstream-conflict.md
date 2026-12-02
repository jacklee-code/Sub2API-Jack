# Upstream v0.2.27 needs manual integration

Target commit: `4f41f253f4422753ce7ba16f7ad7ab5d0bdf05e5`

Conflicting paths:

```
backend/go.sum
backend/internal/handler/openai_chat_completions.go
backend/internal/handler/openai_embeddings.go
backend/internal/handler/openai_gateway_handler.go
backend/internal/handler/openai_images.go
backend/internal/service/openai_ws_forwarder_ingress.go
```

Merge the target, remove this file, update upstream.json and rerun Jack checks.
