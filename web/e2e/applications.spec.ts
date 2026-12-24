import { expect, test, type Page } from "@playwright/test";
import { expectAccessible, ID, signInWithToken } from "./support";

// The application map behind the page's real policy (style-src 'self'),
// opened first: nothing else has registered the graph engine or claimed
// cytoscape's style before it.

/** Content-security-policy violations the page reports, collected from the first script on. */
async function watchCsp(page: Page): Promise<() => Promise<string[]>> {
  await page.addInitScript(() => {
    const w = window as unknown as { __csp: string[] };
    w.__csp = [];
    document.addEventListener("securitypolicyviolation", (e) => w.__csp.push(`${e.violatedDirective} ${e.blockedURI}`));
  });
  const consoleErrors: string[] = [];
  page.on("console", (m) => {
    if (m.type() === "error" && /Content Security Policy|Refused to/i.test(m.text())) consoleErrors.push(m.text());
  });
  return async () => [...consoleErrors, ...(await page.evaluate(() => (window as unknown as { __csp: string[] }).__csp))];
}

test("the application map draws with no policy violation", async ({ page }) => {
  const violations = await watchCsp(page);
  await signInWithToken(page, "/applications?tab=map");
  const map = page.locator('.appmap-canvas[data-state="ready"]');
  await expect(map).toHaveAttribute("data-edges", "2");
  await expect(map.locator("canvas").first()).toBeVisible();
  await page.getByRole("checkbox", { name: "Show evidence links" }).check();
  await expect(map).toHaveAttribute("data-edges", "4");
  await expect(page.locator('.appmap-canvas[data-state="ready"][data-overlaps="0"]')).toBeVisible();
  await expectAccessible(page);
  expect(await violations()).toEqual([]);
});

test("the dependencies of an application draw with no policy violation", async ({ page }) => {
  const violations = await watchCsp(page);
  await signInWithToken(page, `/objects/${ID.billing}`);
  const graph = page.locator('.appmap-canvas-card[data-state="ready"]');
  await expect(graph).toHaveAttribute("data-edges", "3");
  await expect(graph.locator("canvas").first()).toBeVisible();
  await expectAccessible(page);
  expect(await violations()).toEqual([]);
});
