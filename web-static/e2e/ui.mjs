// Reading the page, shared by the e2e scripts.
export const fields = ["input_total", "input_uncached", "cache_read", "cache_write", "output_total", "reasoning_output"];

export const value = async (locator) => {
  const el = locator.locator("[data-value]");
  return (await el.count()) ? Number(await el.first().getAttribute("data-value")) : null;
};

export const open = (page, hash) => page.evaluate((h) => (location.hash = h), hash);

/** Totals of "Visão geral" over everything. Null: not informed by the source. */
export async function totals(page) {
  await open(page, "visao");
  await page.getByRole("combobox", { name: "Período" }).selectOption("all");
  const out = {};
  for (const f of [...fields, "requests", "sessions"]) out[f] = await value(page.locator(`[data-total="${f}"]`));
  return out;
}

/** The same figures from a native report group and the sessions with usage. */
export const expected = (group, sessions) => ({
  ...Object.fromEntries(fields.map((f) => [f, group.tokens[f] ?? null])),
  requests: group.tokens.samples,
  sessions,
});
