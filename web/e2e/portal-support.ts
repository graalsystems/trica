import { test, type Page } from "@playwright/test";

/**
 * Signs in to the portal as a persona of the fake provider, which has no login form: a
 * cookie says who it is. Signing in as somebody else starts from a fresh session.
 */
export async function signInAs(page: Page, user: string, path = "/portal"): Promise<void> {
  await page.context().addCookies([{ name: "e2e_user", value: user, url: new URL("/", test.info().project.use.baseURL).toString() }]);
  // The token of whoever signed in before is kept by the tab: forget it, from a file of the
  // same origin that runs nothing.
  await page.goto("/favicon.svg");
  await page.evaluate(() => window.sessionStorage.clear());
  await page.goto(path);
  await page.getByRole("button", { name: "Sign in with SSO" }).click();
}
