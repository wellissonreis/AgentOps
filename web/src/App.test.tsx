import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { AlertsView } from "./Alerts";
import { activeFilters, emptyFilters } from "./api";
import { CompareView } from "./Compare";
import { Export } from "./Export";
import { alertsReport, compareReport, overview, preview, sessionList } from "./fixtures";
import { Event } from "./SessionDetail";
import { OverviewView } from "./Overview";
import { Sessions } from "./Sessions";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("overview shows gaps and never turns unavailable into zero", () => {
  render(<OverviewView d={overview} />);
  expect(screen.getByText("tokens de saída", { selector: "span" }).nextSibling?.textContent).toBe("indisponível");
  expect(screen.getByText("lacuna: sem eventos")).toBeTruthy();
});

test("sessions are paged through the API with the filters", async () => {
  const fetch = vi.fn(async (_: string) => new Response(JSON.stringify(sessionList)));
  vi.stubGlobal("fetch", fetch);
  render(<Sessions filters={{ ...emptyFilters, account: "claude2" }} reload={0} />);
  expect(await screen.findByText("fixture-sour")).toBeTruthy();
  expect(screen.getByText("página 1 de 2 · 30 itens")).toBeTruthy();
  fireEvent.click(screen.getByText("próxima"));
  await screen.findByText("fixture-sour");
  expect(fetch.mock.calls.map((c) => c[0])).toEqual([
    "/api/sessions?period=7d&account=claude2&page=1",
    "/api/sessions?period=7d&account=claude2&page=2",
  ]);
});

test("explicit dates replace the named period", () => {
  expect(activeFilters({ ...emptyFilters, from: "2026-11-01" })).toEqual({ from: "2026-11-01" });
});

test("event content is text, and withheld content says why", () => {
  const base = { event_id: "e", kind: "message.user", quality: "observed" };
  const { container, rerender } = render(
    <Event e={{ ...base, content: { text: "<img src=x onerror=alert(1)>", original_bytes: 28 } }} timeZone="UTC" />,
  );
  expect(container.querySelector("img")).toBeNull();
  expect(screen.getByText("<img src=x onerror=alert(1)>")).toBeTruthy();
  rerender(<Event e={{ ...base, content_withheld: "policy" }} timeZone="UTC" />);
  expect(screen.getByText("conteúdo não exibido pela política do projeto")).toBeTruthy();
});

test("forensic export needs a preview and an explicit review", async () => {
  const fetch = vi.fn(async (path: string, _?: RequestInit) =>
    path.endsWith("preview") ? new Response(JSON.stringify(preview)) : new Response("zip"),
  );
  vi.stubGlobal("fetch", fetch);
  URL.createObjectURL = vi.fn(() => "blob:fixture");
  URL.revokeObjectURL = vi.fn();
  HTMLAnchorElement.prototype.click = vi.fn();
  render(<Export filters={emptyFilters} forensicAllowed />);
  expect(screen.queryByText("baixar ZIP")).toBeNull();
  fireEvent.change(screen.getByRole("combobox"), { target: { value: "forensic" } });
  fireEvent.click(screen.getByText("gerar prévia"));
  const download = (await screen.findByText("baixar ZIP")) as HTMLButtonElement;
  expect(download.disabled).toBe(true);
  fireEvent.click(screen.getByRole("checkbox"));
  fireEvent.click(download);
  await screen.findByText("pacote baixado; revise-o antes de compartilhar");
  expect(JSON.parse(fetch.mock.calls[1][1]!.body as string)).toEqual({ period: "7d", forensic: true, confirm: "fixture-token" });
  // Changing the selection discards the preview.
  fireEvent.change(screen.getByRole("combobox"), { target: { value: "compact" } });
  expect(screen.queryByText("baixar ZIP")).toBeNull();
});

test("export refuses filters it cannot apply", () => {
  render(<Export filters={{ ...emptyFilters, model: "m" }} forensicAllowed />);
  expect(screen.queryByText("gerar prévia")).toBeNull();
});

test("comparison shows its warnings, uncertainty and unavailable values", () => {
  render(<CompareView d={compareReport} />);
  expect(screen.getByText("FIXTURE: amostra insuficiente")).toBeTruthy();
  expect(screen.getByText("amostra pequena")).toBeTruthy();
  expect(screen.getByText("0/1 (0%–79%)")).toBeTruthy();
  expect(screen.getByText("indisponível (n=0/1)", { selector: "td:last-child" })).toBeTruthy();
  expect(screen.getByText("Indisponível: escolha um período com início e fim.")).toBeTruthy();
});

test("alerts show evidence and limit; missing data is not a pass", () => {
  render(<AlertsView d={alertsReport} />);
  expect(screen.getByText("repetição de ferramenta · alerta")).toBeTruthy();
  expect(screen.getByText("espera · dados insuficientes (não é zero)")).toBeTruthy();
  expect(screen.getByText("FIXTURE evidência")).toBeTruthy();
  expect(screen.getByText("fixture Bash").getAttribute("href")).toBe("#/sessions/fixture-session");
});
