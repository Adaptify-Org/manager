"""One fixed, board-admitted GLM provider. Never fall back to another model."""

MODEL_ID = "zai-org/GLM-5.3-Flash"
PROVIDER = "baseten"
MODEL = f"{MODEL_ID}:{PROVIDER}"
EFFORT = "low"
MAX_OUTPUT = 131072


def check_route(data):
    provider = next((p for p in data["providers"] if p["provider"] == PROVIDER), {})
    if (
        data.get("id") != MODEL_ID
        or provider.get("status") != "live"
        or not provider.get("supports_tools")
        or (provider.get("max_completion_tokens") or 0) < MAX_OUTPUT
        or (provider.get("context_length") or 0) < 1048576
        or EFFORT not in data.get("reasoning", {}).get("supported_efforts", [])
    ):
        raise SystemExit(
            f"Hugging Face does not list a compatible {MODEL} route. No trials started."
        )
