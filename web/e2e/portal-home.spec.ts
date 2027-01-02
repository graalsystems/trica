import { expect, test, type Page } from "@playwright/test";
import { expectAccessible } from "./support";

// The home of the portal: categories, search and the keyboard, in both themes and both
// languages, on a phone 360 px wide. The mock desk has no categories of its own: the answer
// of GET /desk/types is completed here, so that the page sees what a categorised file gives.

// Signs in as the given user whatever the language of the page: the button label differs.
async function signInAs(page: Page, user: string, path = "/portal"): Promise<void> {
  await page.context().addCookies([{ name: "e2e_user", value: user, url: new URL("/", test.info().project.use.baseURL).toString() }]);
  await page.goto("/favicon.svg");
  await page.evaluate(() => window.sessionStorage.clear());
  await page.goto(path);
  await page.getByRole("button", { name: /SSO/ }).click();
}

async function categorise(page: Page) {
  await page.route("**/api/v1/desk/types", async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    body.categories = [
      { key: "hardware", title: { en: "Hardware", fr: "Matériel" }, description: { en: "Devices and screens", fr: "Postes et écrans" }, icon: "laptop" },
      { key: "nothing", title: { en: "Nothing here", fr: "Rien ici" }, description: {}, icon: "star" },
    ];
    body.types = body.types.map((t: { key: string }) =>
      t.key === "standard-hardware" ? { ...t, category: "hardware", keywords: { en: ["laptop"], fr: ["ordinateur"] } } : t,
    );
    await route.fulfill({ response, json: body });
  });
}

const narrow = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth);

for (const colorScheme of ["dark", "light"] as const) {
  for (const [locale, hardware, group, search] of [
    ["en-US", "Standard hardware", "Hardware", "Search the requests"],
    ["fr-FR", "Matériel standard", "Matériel", "Rechercher une demande"],
  ] as const) {
    test.describe(`${colorScheme} theme, ${locale}`, () => {
      test.use({ colorScheme, locale, viewport: { width: 360, height: 780 } });

      test("the home is grouped, accessible and does not scroll sideways", async ({ page }) => {
        await categorise(page);
        await signInAs(page, "dora");
        await expect(page.getByRole("heading", { level: 2, name: group })).toBeVisible();
        await expect(page.getByRole("heading", { level: 3, name: hardware })).toBeVisible();
        await expect(page.getByRole("heading", { name: /Nothing here|Rien ici/ })).toHaveCount(0);
        expect(await narrow(page)).toBe(true);
        await expectAccessible(page);
      });

      test("the keyboard alone finds a type by a keyword and opens it", async ({ page }) => {
        await categorise(page);
        await signInAs(page, "dora");
        const field = page.getByRole("searchbox", { name: search });
        await expect(field).toBeVisible();
        await expect(field).not.toBeFocused();
        await page.keyboard.press("/");
        await expect(field).toBeFocused();
        await page.keyboard.type("ORDINATEUR");
        await expect(page.getByRole("heading", { level: 3 })).toHaveCount(1);
        await expect(page.getByRole("status").filter({ hasText: /\d/ })).toBeAttached();
        await page.keyboard.press("Tab");
        await expect(page.getByRole("link", { name: hardware, exact: true })).toBeFocused();
        await page.keyboard.press("Enter");
        await expect(page).toHaveURL(/\/portal\/new\/standard-hardware$/);
      });

      test("a search with no result says so, accessibly", async ({ page }) => {
        await categorise(page);
        await signInAs(page, "dora");
        await page.getByRole("searchbox", { name: search }).fill("zzzzzz");
        await expect(page.getByText(/zzzzzz/).first()).toBeVisible();
        expect(await narrow(page)).toBe(true);
        await expectAccessible(page);
      });
    });
  }
}
