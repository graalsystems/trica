import { expect, test } from "@playwright/test";
import { expectAccessible } from "./support";
import { signInAs } from "./portal-support";

// Filing a request on a phone-sized screen, against the mock desk.

test.use({ viewport: { width: 390, height: 844 } });

test("a requester picks a model, sees who will approve and sends it", async ({ page }) => {
  await signInAs(page, "alice");
  await expect(page.getByRole("heading", { level: 3, name: "Standard hardware" })).toBeVisible();
  await expectAccessible(page);
  await page.screenshot({ path: test.info().outputPath("catalogue.png"), fullPage: true });

  await page.getByRole("link", { name: "Standard hardware", exact: true }).click();
  await page.getByRole("button", { name: "Check who will approve" }).click();
  await expect(page.getByRole("alert")).toBeFocused();
  await expect(page.getByRole("alert")).toContainText("Model: is required");

  await page.getByRole("radio", { name: /^Laptop(?!,)/ }).check();
  await page.getByRole("radio", { name: "Replacement" }).check();
  await page.getByRole("textbox", { name: /Delivery site/ }).fill("Building 2");
  await page.getByRole("button", { name: "Check who will approve" }).click();
  await expect(page.getByRole("region", { name: "Who will approve" })).toContainText("Purchasing");
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await expectAccessible(page);
  await page.screenshot({ path: test.info().outputPath("form.png"), fullPage: true });

  await page.getByRole("button", { name: "Send the request" }).click();
  await expect(page.getByText(/was filed/)).toBeVisible();
  await expectAccessible(page);
  const key = /REQ-\d{6}/.exec(page.url())?.[0] ?? "";

  // Somebody else, who holds the approval group, finds it in their inbox and decides.
  await signInAs(page, "bob", "/portal/approvals");
  await expect(page.getByText(key)).toBeVisible();
  await expectAccessible(page);
  await page.screenshot({ path: test.info().outputPath("approvals.png"), fullPage: true });
  await page.locator(".card", { hasText: key }).getByRole("link").click();
  await page.getByRole("button", { name: "Reject" }).click();
  await expect(page.getByRole("alert")).toHaveText("Say why you reject it.");
  await expectAccessible(page);
  await page.screenshot({ path: test.info().outputPath("decision.png"), fullPage: true });
  await page.getByRole("button", { name: "Approve" }).click();
  await expect(page.getByRole("button", { name: "Approve" })).toHaveCount(0);
  await expect(page.getByRole("region", { name: "Approvals" })).toContainText("Approved");
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await expectAccessible(page);
  await page.screenshot({ path: test.info().outputPath("ticket.png"), fullPage: true });
});

test("the desk speaks the reader's language, titles and groups included", async ({ page }) => {
  await signInAs(page, "alice");
  // Signing in is over before the language changes and the page is left.
  await expect(page.getByRole("heading", { level: 3, name: "Standard hardware" })).toBeVisible();
  await page.evaluate(() => window.localStorage.setItem("trica.locale", "fr"));
  await page.goto("/portal/new/standard-hardware");
  await page.getByRole("radio", { name: /^Écran/ }).check();
  await page.getByRole("radio", { name: "Remplacement" }).check();
  await page.getByRole("button", { name: "Voir qui approuvera" }).click();
  const plan = page.getByRole("region", { name: "Qui approuvera" });
  await expect(plan).toContainText("Écran");
  await expect(plan).toContainText("Petits achats");
  await page.getByRole("button", { name: "Envoyer la demande" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Écran" })).toBeVisible();
  await expect(page.getByRole("list").filter({ hasText: "Petits achats" })).toBeVisible();
});

test("a device is already chosen and comes with the request", async ({ page }) => {
  await signInAs(page, "alice");
  await page.getByRole("link", { name: "Device issue", exact: true }).click();
  // Alice uses one device: it is chosen, and can be changed for words.
  await expect(page.getByRole("radio", { name: /lap-alice/ })).toBeChecked();
  await expectAccessible(page);
  await page.getByRole("button", { name: "Send the request" }).click();
  await expect(page.getByText(/was filed/)).toBeVisible();
  await expect(page.getByText("SN-A1")).toBeVisible();
  await expect(page.getByRole("link", { name: "Open in the inventory" })).toHaveCount(0);
});
