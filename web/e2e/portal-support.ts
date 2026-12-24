import { test, type Page } from "@playwright/test";

/**
 * Signs in to the portal as a persona of the fake provider, which has no login form: a
 * cookie says who it is. Signing in as somebody else starts from a fresh session.
 */
export async function signInAs(page: Page, user: string, path = "/portal"): Promise<void> {
  await page.context().addCookies([{ name: "e2e_user", value: user, url: new URL("/", test.info().project.use.baseURL).toString() }]);
  await page.goto(path);
  await page.getByRole("button", { name: "Sign in with SSO" }).click();
}
