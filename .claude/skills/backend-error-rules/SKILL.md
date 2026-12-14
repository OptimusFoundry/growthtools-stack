---
name: backend-error-rules
description: Gives the six error-handling rules for the Go services under services/. They cover the two-tier log strategy, domain error variables, the `handleError` switch, binding validation and the `apierrors` status codes. Use when a task adds, edits or reviews an error path in a Go service under services/. This includes a new domain `ErrXxx` variable, the error logs of a processor, the `handleError` switch of a handler and request-binding validation.
---

# Error handling rules (Go services)

These rules apply to each error path in `services/<svc>/`, from the processor to the HTTP response. Each rule is one line. The arrow at the end of a rule points to the doc section that holds the worked example. When you need the example or the full reason, read that section.

## Rules

- **E-1** Log each failure one time, in two tiers. The processor logs the full context at Error level, because it knows the root cause. The handler maps the error through `apierrors` at Info level. A second log of the same failure hides the root cause among duplicate lines. `→ services/core/docs/ERROR-HANDLING.md#two-tier-strategy`
- **E-2** Declare each domain error as a package-level `ErrXxx` variable in the processor package. Map `store.ErrNotFound` to a domain `ErrXxx`, so that the handler does not depend on store errors. `→ services/core/docs/ERROR-HANDLING.md#error-definition`
- **E-3** Give each handler one `handleError(c, err)` switch that maps each processor `ErrXxx` to an `apierrors` function. Do not send an error with a raw `c.JSON` call, because the response then skips the shared error shape. `→ services/core/docs/ERROR-HANDLING.md#handler-layer`
- **E-4** If request binding fails, return `apierrors.ValidationError(c, err)`. `→ services/core/docs/ERROR-HANDLING.md#validation-errors`
- **E-5** A new error mapping has three parts: the `ErrXxx` variable, a `handleError` case and a test that reaches that case. Add all three, because a missing case returns 500 and a missing test leaves the case unchecked. `→ services/core/docs/ERROR-HANDLING.md#adding-new-error-mappings`
- **E-6** The `apierrors` functions give these status codes. `BadRequest` and `ValidationError` give 400. `Unauthorized` gives 401, `Forbidden` gives 403 and `NotFound` gives 404. `Conflict` gives 409, `InternalError` gives 500 and `ServiceUnavailable` gives 503. `→ services/core/docs/ERROR-HANDLING.md#available-apierrors-functions`

## Gotchas

- If the processor wraps an `ErrXxx` with `%w`, a plain `case ErrXxx:` in `switch err` does not match. Use `errors.Is` in each case. Otherwise the error reaches the default case and returns 500.
- An unmapped `store.ErrNotFound` that reaches `handleError` also falls to the default case. The client then gets 500 for a missing record, not 404.

## Findings

When you flag a violation, cite the rule ID, for example `E-3: raw c.JSON on an error path`. A reviewer can check a finding that names a rule ID. A finding such as "error handling issue" names no rule, so a reviewer cannot check it.
