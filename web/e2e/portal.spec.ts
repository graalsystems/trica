import { expect, test } from "@playwright/test";
import { expectAccessible } from "./support";
import { signInAs } from "./portal-support";

// The life of a request on a phone-sized screen, against the mock desk: filed by one person,
// approved by a second, handed to the provider and recorded as done by a third, and read
// again by the first.

test.use({ viewport: { width: 390, height: 844 } });

test("a request is filed, approved, handled and resolved", async ({ page }) => {
  const narrow = async () => expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

  await signInAs(page, "alice");
  await page.getByRole("link", { name: "Standard hardware", exact: true }).click();
  await page.getByRole("radio", { name: /^Screen/ }).check();
  await page.getByRole("radio", { name: "New joiner" }).check();
  await page.getByRole("button", { name: "Check who will approve" }).click();
  await page.getByRole("button", { name: "Send the request" }).click();
  await expect(page.getByText(/was filed/)).toBeVisible();
  const key = /REQ-\d{6}/.exec(page.url())?.[0] ?? "";
  const path = `/portal/tickets/${key}`;

  await signInAs(page, "bob", path);
  await page.getByRole("button", { name: "Approve" }).click();
  await expect(page.getByRole("region", { name: "Approvals" })).toContainText("Approved");

  await signInAs(page, "carol", "/portal/work");
  await page.locator(".card", { hasText: key }).getByRole("link").click();
  // The exact text is on the screen before anything is clicked.
  await expect(page.locator(".portal-handoff-text")).toContainText(`Our reference: ${key}.`);
  await narrow();
  await expectAccessible(page);
  await page.screenshot({ path: test.info().outputPath("handoff.png"), fullPage: true });
  await page.getByRole("button", { name: "I have sent it" }).click();
  await expect(page.getByRole("region", { name: "Work" })).toContainText("With the provider");
  await page.getByRole("textbox", { name: /reference for/ }).fill("EX-42");
  await page.getByRole("button", { name: "Save the reference" }).click();
  await expect(page.getByText("Reference: EX-42")).toBeVisible();
  await page.getByRole("button", { name: /Mark .* as done/ }).click();
  await expect(page.getByText("Resolved")).toBeVisible();

  await signInAs(page, "alice", path);
  await expect(page.getByText("Resolved")).toBeVisible();
  await expect(page.getByRole("region", { name: "Work" })).toContainText("Done");
  await expect(page.getByRole("button", { name: "Reopen the request" })).toBeVisible();
  await expect(page.getByText("Text given to the provider")).toHaveCount(0);
  await narrow();
  await expectAccessible(page);
  await page.screenshot({ path: test.info().outputPath("resolved.png"), fullPage: true });
});
