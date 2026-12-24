import { expect, test, type Page } from "@playwright/test";
import { expectAccessible } from "./support";

// The portal of the service desk (ADR 0079), as a phone sees it: single sign-on only, one
// column, nothing of the console.

test.use({ viewport: { width: 390, height: 844 } });

/** Signs in at `path` as a persona of the fake provider. */
async function signInAs(page: Page, user: string, path = "/portal"): Promise<void> {
  await page.context().addCookies([{ name: "e2e_user", value: user, url: new URL("/", test.info().project.use.baseURL).toString() }]);
  await page.goto(path);
  await page.getByRole("button", { name: "Sign in with SSO" }).click();
}

test("a requester signs in with SSO and gets the portal, without the console", async ({ page }) => {
  await page.goto("/portal");
  await expect(page.getByRole("button", { name: "Sign in with SSO" })).toBeVisible();
  await expect(page.locator("#token")).toHaveCount(0);
  await expectAccessible(page);

  await signInAs(page, "alice", "/");
  await expect(page).toHaveURL(/\/portal$/);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("New request");
  await expect(page.getByRole("heading", { level: 2, name: "Standard hardware" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Objects" })).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await expectAccessible(page);

  await page.getByRole("link", { name: "My requests" }).click();
  await expect(page.getByText("You have no request yet.")).toBeVisible();
  await expectAccessible(page);
});

test("an account with no right is told so", async ({ page }) => {
  await signInAs(page, "nobody");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("No access to the service desk");
  await expectAccessible(page);
});
