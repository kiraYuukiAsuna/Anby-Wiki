"""Internal Semantic Kernel boundary for structured extraction.

The service is intentionally stateless and has no database access. The Go
application supplies one short-lived, decrypted provider configuration per
request over the private Compose network. Prompts, credentials and model
responses are never logged here.
"""

from __future__ import annotations

import asyncio
import base64
import binascii
import json
import os
import secrets
import time
import uuid
from typing import Any, Literal

import openai
import jsonschema
from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse, StreamingResponse
from openai import AsyncOpenAI
from pydantic import AnyHttpUrl, BaseModel, ConfigDict, Field, SecretStr
from semantic_kernel.connectors.ai.chat_completion_client_base import (
    ChatCompletionClientBase,
)
from semantic_kernel.connectors.ai.prompt_execution_settings import (
    PromptExecutionSettings,
)
from semantic_kernel.contents.chat_history import ChatHistory
from semantic_kernel.contents.chat_message_content import ChatMessageContent
from semantic_kernel.contents.utils.author_role import AuthorRole

PROTOCOL_VERSION = 2
EVENT_ATTEMPT_STARTED = "attempt_started"
EVENT_ATTEMPT_FINISHED = "attempt_finished"
EVENT_RESULT = "result"
INTERNAL_TOKEN = os.environ.get("AI_KERNEL_INTERNAL_TOKEN", "")
DEEPSEEK_MAX_OUTPUT_TOKENS = 8192
MAX_IMAGE_BYTES = 16 * 1024 * 1024
BASE64_VALIDATE_CHUNK_CHARS = 65536
QUOTA_EXHAUSTED_CODE = "quota_exhausted"
PROVIDER_QUOTA_CODES = frozenset({"insufficient_quota", "billing_hard_limit_reached"})

app = FastAPI(
    title="Anby Wiki AI Kernel",
    version="2",
    docs_url=None,
    redoc_url=None,
    openapi_url=None,
)


class RuntimeConfig(BaseModel):
    model_config = ConfigDict(extra="forbid")

    provider: Literal["openai-compatible", "deepseek"]
    base_url: AnyHttpUrl
    api_key: SecretStr
    model: str = Field(min_length=1, max_length=256)
    response_format: Literal["json_object", "json_schema"]
    request_timeout_seconds: int = Field(ge=5, le=300)
    max_attempts: int = Field(ge=1, le=5)


class ImageInput(BaseModel):
    model_config = ConfigDict(extra="forbid")

    media_type: Literal["image/jpeg", "image/png"]
    data_base64: str = Field(min_length=1, max_length=22_400_000)


class GenerateRequest(BaseModel):
    model_config = ConfigDict(extra="forbid")

    version: Literal[2]
    config: RuntimeConfig
    system_prompt: str = Field(min_length=1)
    user_prompt: str = Field(min_length=1)
    json_schema: dict[str, Any]
    images: list[ImageInput] = Field(default_factory=list, max_length=4)


class OpenAICompatibleExecutionSettings(PromptExecutionSettings):
    """Execution settings carried through the Semantic Kernel boundary."""

    temperature: float = 0
    response_format: dict[str, Any] = Field(default_factory=dict)
    extra_body: dict[str, Any] | None = None
    max_tokens: int | None = Field(default=None, ge=1)
    images: list[ImageInput] = Field(default_factory=list, max_length=4)
    request_id: str = ""


class ModelOutputTruncatedError(ValueError):
    pass


def provider_status_error_code(status_code: int) -> str:
    if status_code in (401, 403):
        return "authentication_failed"
    if status_code == 429:
        return "rate_limited"
    if 400 <= status_code < 500:
        return "invalid_request"
    return "provider_unavailable"


class OpenAICompatibleChatCompletion(ChatCompletionClientBase):
    """Small SK connector for providers implementing the OpenAI chat API.

    Semantic Kernel's bundled OpenAI package imports every optional connector,
    including Azure and realtime media dependencies. Anby only needs chat
    completion, so this service implements the documented SK abstraction while
    delegating transport to the official OpenAI client.
    """

    client: Any = Field(exclude=True)

    def get_prompt_execution_settings_class(
        self,
    ) -> type[OpenAICompatibleExecutionSettings]:
        return OpenAICompatibleExecutionSettings

    async def _inner_get_chat_message_contents(
        self,
        chat_history: ChatHistory,
        settings: PromptExecutionSettings,
    ) -> list[ChatMessageContent]:
        if not isinstance(settings, OpenAICompatibleExecutionSettings):
            settings = OpenAICompatibleExecutionSettings.from_prompt_execution_settings(
                settings
            )

        messages: list[dict[str, Any]] = []
        images_attached = False
        for message in chat_history.messages:
            content: Any = message.content or ""
            if (
                message.role == AuthorRole.USER
                and settings.images
                and not images_attached
            ):
                content = [{"type": "text", "text": content}]
                content.extend(
                    {
                        "type": "image_url",
                        "image_url": {
                            "url": (
                                f"data:{image.media_type};base64,"
                                f"{image.data_base64}"
                            ),
                            "detail": "high",
                        },
                    }
                    for image in settings.images
                )
                images_attached = True
            messages.append({"role": message.role.value, "content": content})

        request: dict[str, Any] = {
            "model": self.ai_model_id,
            "messages": messages,
            "temperature": settings.temperature,
            "response_format": settings.response_format,
        }
        if settings.extra_body:
            request["extra_body"] = settings.extra_body
        if settings.max_tokens is not None:
            request["max_tokens"] = settings.max_tokens
        if settings.request_id:
            request["extra_headers"] = {"X-Client-Request-Id": settings.request_id}

        response = await self.client.chat.completions.create(**request)
        choice = response.choices[0] if response.choices else None
        content = (
            choice.message.content
            if (choice is not None and choice.message is not None)
            else None
        )
        finish_reason = getattr(choice, "finish_reason", None)
        return [
            ChatMessageContent(
                role=AuthorRole.ASSISTANT,
                content=content or "",
                inner_content=response,
                ai_model_id=self.ai_model_id,
                metadata={"usage": response.usage, "finish_reason": finish_reason},
            )
        ]


def error_response(status: int, code: str, message: str, temporary: bool) -> JSONResponse:
    return JSONResponse(
        status_code=status,
        content={"code": code, "message": message, "temporary": temporary},
    )


def authorized(token: str | None) -> bool:
    return bool(INTERNAL_TOKEN) and bool(token) and secrets.compare_digest(token, INTERNAL_TOKEN)


def system_prompt_with_schema(system_prompt: str, schema: dict[str, Any]) -> str:
    encoded = json.dumps(schema, ensure_ascii=False, separators=(",", ":"))
    return (
        system_prompt
        + "\n\nRequired output JSON Schema (use exactly these property names and nesting):\n"
        + encoded
    )


def schema_validation_feedback(error: jsonschema.ValidationError) -> str:
    path = "$"
    for item in error.absolute_path:
        path += f"[{item}]" if isinstance(item, int) else f".{item}"
    detail = error.message[:500]
    return (
        "The previous JSON violated the required schema at "
        f"{path} ({error.validator}): {detail}. "
        "Return a complete replacement JSON object; do not explain the correction."
    )


def schema_validation_location(error: jsonschema.ValidationError) -> str:
    path = "$"
    for item in error.absolute_path:
        path += f"[{item}]" if isinstance(item, int) else f".{item}"
    return f"{path} ({error.validator})"


@app.get("/healthz")
async def healthz() -> dict[str, Any]:
    return {"status": "ok", "version": PROTOCOL_VERSION}


@app.middleware("http")
async def internal_authentication(request: Request, call_next: Any) -> JSONResponse:
    if request.url.path == "/v1/generate" and not authorized(
        request.headers.get("X-Anby-Internal-Token")
    ):
        return error_response(401, "unauthorized", "internal authentication failed", False)
    return await call_next(request)


@app.post("/v1/generate")
async def generate(payload: GenerateRequest) -> Any:
    # Protocol v2 emits a receipt before each physical call. If Go disconnects
    # after that receipt it retains an explicitly unreported attempt instead of
    # losing the entire call's audit trail.
    attempts: list[dict[str, Any]] = []

    async def stream():
        queue: asyncio.Queue[dict[str, Any]] = asyncio.Queue()

        async def produce():
            try:
                result = await generate_result(payload, attempts, queue.put_nowait)
                queue.put_nowait({
                    "type": EVENT_RESULT, "status": result.status_code,
                    "body": json.loads(result.body),
                })
            except asyncio.CancelledError:
                raise
            except Exception:
                queue.put_nowait({
                    "type": EVENT_RESULT, "status": 500,
                    "body": {"code": "internal_error", "temporary": False},
                })

        task = asyncio.create_task(produce())
        try:
            while True:
                event = await queue.get()
                yield json.dumps(event, ensure_ascii=False, separators=(",", ":")) + "\n"
                if event["type"] == EVENT_RESULT:
                    break
        finally:
            task.cancel()
            try:
                await task
            except asyncio.CancelledError:
                pass

    return StreamingResponse(stream(), media_type="application/x-ndjson",
                             headers={"X-Anby-Protocol-Version": str(PROTOCOL_VERSION)})


def decoded_base64_size(data: str) -> int:
    """Validate strict RFC 4648 base64 and return exact decoded byte length.

    Validates in bounded 64 KiB character slices (~48 KiB temporary bytes) so
    up to 4x16 MiB image payloads never materialize decoded buffers in memory.
    """
    if not data or len(data) % 4 != 0 or not data.isascii():
        raise ValueError("invalid base64 length or encoding")
    total = 0
    end = len(data)
    for offset in range(0, end, BASE64_VALIDATE_CHUNK_CHARS):
        chunk = data[offset : offset + BASE64_VALIDATE_CHUNK_CHARS]
        if offset + BASE64_VALIDATE_CHUNK_CHARS < end and "=" in chunk:
            raise ValueError("interior base64 padding")
        total += len(base64.b64decode(chunk, validate=True))
    return total


def is_openai_strict_schema(schema: Any) -> bool:
    """Check whether a JSON Schema satisfies OpenAI Structured Outputs strict rules.

    OpenAI strict mode rejects schemas with oneOf/not/patternProperties, objects
    whose additionalProperties is not False, or objects with optional properties
    missing from `required`.
    """
    if not isinstance(schema, dict):
        return False
    for unsupported in ("oneOf", "not", "patternProperties", "dependentRequired", "if", "then", "else"):
        if unsupported in schema:
            return False
    if schema.get("type") == "object" or "properties" in schema:
        if schema.get("additionalProperties") is not False:
            return False
        properties = schema.get("properties")
        if isinstance(properties, dict):
            required = schema.get("required")
            if not isinstance(required, list) or set(required) != set(properties.keys()):
                return False
            for prop_schema in properties.values():
                if not is_openai_strict_schema(prop_schema):
                    return False
    if "items" in schema:
        items = schema["items"]
        if isinstance(items, dict) and not is_openai_strict_schema(items):
            return False
    for composite in ("anyOf", "allOf"):
        if composite in schema:
            branches = schema[composite]
            if not isinstance(branches, list) or not all(
                is_openai_strict_schema(branch) for branch in branches
            ):
                return False
    for defs_key in ("$defs", "definitions"):
        defs = schema.get(defs_key)
        if isinstance(defs, dict):
            for def_schema in defs.values():
                if not is_openai_strict_schema(def_schema):
                    return False
    return True


async def generate_result(payload: GenerateRequest, attempts: list[dict[str, Any]], emit: Any) -> JSONResponse:
    config = payload.config
    try:
        jsonschema.Draft202012Validator.check_schema(payload.json_schema)
    except jsonschema.SchemaError:
        return error_response(500, "invalid_schema", "structured output schema is invalid", False)
    for image in payload.images:
        try:
            decoded_len = decoded_base64_size(image.data_base64)
        except (binascii.Error, ValueError):
            return error_response(
                422, "invalid_image", "image data is not valid base64", False
            )
        if decoded_len <= 0 or decoded_len > MAX_IMAGE_BYTES:
            return error_response(
                422, "invalid_image", "image data size is outside the allowed range", False
            )
    client = AsyncOpenAI(
        api_key=config.api_key.get_secret_value(),
        base_url=str(config.base_url).rstrip("/"),
        timeout=float(config.request_timeout_seconds),
        max_retries=0,
    )
    service = OpenAICompatibleChatCompletion(
        ai_model_id=config.model,
        service_id="anby-extraction",
        client=client,
    )
    system_prompt = payload.system_prompt
    if config.response_format == "json_object":
        system_prompt = system_prompt_with_schema(system_prompt, payload.json_schema)
    history = ChatHistory(system_message=system_prompt)
    history.add_user_message(payload.user_prompt)

    response_format: dict[str, Any]
    if config.response_format == "json_schema":
        response_format = {
            "type": "json_schema",
            "json_schema": {
                "name": "anby_structured_output",
                "strict": is_openai_strict_schema(payload.json_schema),
                "schema": payload.json_schema,
            },
        }
    else:
        response_format = {"type": "json_object"}

    settings = OpenAICompatibleExecutionSettings(
        service_id="anby-extraction",
        temperature=0,
        response_format=response_format,
        extra_body={"thinking": {"type": "disabled"}}
        if config.provider == "deepseek"
        else None,
        max_tokens=DEEPSEEK_MAX_OUTPUT_TOKENS
        if config.provider == "deepseek"
        else None,
        images=payload.images,
    )

    try:
        for attempt in range(config.max_attempts):
            message: ChatMessageContent | None = None
            started = time.monotonic()
            receipt = {
                "id": str(uuid.uuid4()), "provider": config.provider, "model": config.model,
                "status": "failed", "error_code": "interrupted", "usage_reported": False,
                "input_tokens": 0, "output_tokens": 0, "latency_ms": 0,
            }
            settings.request_id = receipt["id"]
            attempts.append(receipt)
            if emit:
                emit({"type": EVENT_ATTEMPT_STARTED, "attempt": dict(receipt)})
            try:
                message = await asyncio.wait_for(
                    service.get_chat_message_content(chat_history=history, settings=settings),
                    timeout=float(config.request_timeout_seconds) + 5,
                )
                usage = (message.metadata or {}).get("usage") if message else None
                if usage is not None:
                    receipt["input_tokens"] = int(getattr(usage, "prompt_tokens", 0) or 0)
                    receipt["output_tokens"] = int(getattr(usage, "completion_tokens", 0) or 0)
                    receipt["usage_reported"] = (
                        getattr(usage, "prompt_tokens", None) is not None
                        and getattr(usage, "completion_tokens", None) is not None
                    )
                if message is None or not message.content:
                    raise ValueError("empty response")
                if (message.metadata or {}).get("finish_reason") == "length":
                    raise ModelOutputTruncatedError("output reached token limit")
                document = json.loads(message.content)
                if not isinstance(document, dict):
                    raise ValueError("JSON root is not an object")
                jsonschema.validate(
                    instance=document,
                    schema=payload.json_schema,
                    format_checker=jsonschema.Draft202012Validator.FORMAT_CHECKER,
                )
                receipt.update(status="succeeded", error_code="")
                return JSONResponse(
                    status_code=200,
                    content={
                        "version": PROTOCOL_VERSION,
                        "provider": config.provider,
                        "model": config.model,
                        "json": document,
                        "input_tokens": sum(a["input_tokens"] for a in attempts),
                        "output_tokens": sum(a["output_tokens"] for a in attempts),
                    },
                )
            except jsonschema.SchemaError:
                receipt["error_code"] = "invalid_schema"
                return error_response(500, "invalid_schema", "structured output schema is invalid", False)
            except ModelOutputTruncatedError:
                receipt.update(status="invalid_output", error_code="output_truncated")
                if attempt + 1 >= config.max_attempts:
                    return error_response(502, "output_truncated", "model output reached token limit", False)
                history.add_assistant_message("[truncated output]")
                history.add_user_message(
                    "The previous JSON was truncated. Return a complete but concise replacement JSON object. "
                    "Avoid duplicate candidates and use the shortest exact evidence quotations."
                )
            except jsonschema.ValidationError as exc:
                receipt.update(status="invalid_output", error_code="invalid_structured_output")
                if attempt + 1 >= config.max_attempts:
                    location = schema_validation_location(exc)
                    return error_response(
                        502,
                        "invalid_structured_output",
                        f"model output failed schema validation at {location}",
                        False,
                    )
                history.add_assistant_message(message.content)
                history.add_user_message(schema_validation_feedback(exc))
            except (json.JSONDecodeError, TypeError, ValueError):
                receipt.update(status="invalid_output", error_code="invalid_structured_output")
                if attempt + 1 >= config.max_attempts:
                    return error_response(502, "invalid_structured_output", "model output failed schema validation", False)
                assistant_reply = (
                    message.content[:2000]
                    if (message is not None and message.content)
                    else "[empty output]"
                )
                history.add_assistant_message(assistant_reply)
                history.add_user_message(
                    "The previous response was not a complete JSON object. Return a complete replacement JSON object "
                    "that conforms exactly to the supplied schema; do not include Markdown or explanations."
                )
            except (asyncio.TimeoutError, openai.APITimeoutError):
                receipt.update(status="timeout", error_code="timeout")
                if attempt + 1 >= config.max_attempts:
                    return error_response(504, "timeout", "model request timed out", True)
                await asyncio.sleep(2**attempt)
            except openai.RateLimitError as exc:
                receipt["error_code"] = "rate_limited"
                if exc.code in PROVIDER_QUOTA_CODES:
                    receipt["error_code"] = QUOTA_EXHAUSTED_CODE
                    return error_response(
                        429, QUOTA_EXHAUSTED_CODE, "model provider quota is exhausted", False
                    )
                if attempt + 1 >= config.max_attempts:
                    return error_response(429, "rate_limited", "model provider rate limited the request", True)
                await asyncio.sleep(2**attempt)
            except openai.APIConnectionError:
                receipt["error_code"] = "provider_unavailable"
                if attempt + 1 >= config.max_attempts:
                    return error_response(503, "provider_unavailable", "model provider is unavailable", True)
                await asyncio.sleep(2**attempt)
            except openai.APIStatusError as exc:
                receipt["error_code"] = provider_status_error_code(exc.status_code)
                temporary = exc.status_code == 429 or exc.status_code >= 500
                if temporary and attempt + 1 < config.max_attempts:
                    await asyncio.sleep(2**attempt)
                    continue
                status = 503 if temporary else 502
                return error_response(
                    status,
                    provider_status_error_code(exc.status_code),
                    f"model provider returned HTTP {exc.status_code}",
                    temporary,
                )
            finally:
                receipt["latency_ms"] = max(0, int((time.monotonic() - started) * 1000))
                if emit:
                    emit({"type": EVENT_ATTEMPT_FINISHED, "attempt": dict(receipt)})
        return error_response(502, "semantic_kernel_error", "Semantic Kernel request failed", False)
    finally:
        await client.close()


@app.exception_handler(Exception)
async def unexpected_error(_: Request, __: Exception) -> JSONResponse:
    return error_response(500, "internal_error", "AI kernel internal error", False)
