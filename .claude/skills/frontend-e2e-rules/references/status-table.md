# Status code table example

This file holds the worked example for rules E-3 and E-9 to E-11 in `SKILL.md`. The spec drives one test for each status code of `GET /posts`, and it adds one separate test for a network failure. Put the table in the `Error Handling` block of the spec, and in a `Status Code Coverage` block where one exists.

```ts
import { HttpResponse, http } from "msw";
import { expect, test } from "./fixtures/test";

const postsListStatusCases = [
  { status: 200, body: [], expect: /no posts yet/i, label: "empty list" },
  { status: 401, body: { error: "unauthorized" }, expect: /sign in/i, label: "unauthorized" },
  { status: 403, body: { error: "forbidden" }, expect: /not allowed/i, label: "forbidden" },
  { status: 429, body: { error: "rate limited" }, expect: /too many/i, label: "rate limited" },
  { status: 500, body: { error: "server" }, expect: /something went wrong/i, label: "server error" },
] as const;

for (const tc of postsListStatusCases) {
  test(`GET /posts handles ${tc.status}: ${tc.label}`, async ({ network, page }) => {
    network.use(
      http.get("*/api/protected/posts", () =>
        HttpResponse.json(tc.body, { status: tc.status }),
      ),
    );
    await page.goto("/posts");
    await page.waitForLoadState("networkidle");
    const body = await page.textContent("body");
    expect(body).toMatch(tc.expect);
  });
}

test("GET /posts network failure", async ({ network, page }) => {
  network.use(
    http.get("*/api/protected/posts", () => HttpResponse.error()),
  );
  await page.goto("/posts");
  await page.waitForLoadState("networkidle");
  expect(await page.textContent("body")).toMatch(/offline|unavailable|try again/i);
});
```

The example asserts on the text of the body to stay short. In a real spec, assert on a located element, such as `getByRole("alert")` in the region of the list.
