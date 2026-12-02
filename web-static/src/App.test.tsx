import "fake-indexeddb/auto";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";
import { load, loadState, save, wipe } from "./storage";
import type { Progress } from "./progress";
import type { Group, Result } from "./types";

beforeEach(async () => {
  // The previous page may still be reading the database.
  await wipe().catch(() => new Promise((ok) => setTimeout(ok, 20)));
  localStorage.clear();
  history.replaceState(null, "", "#");
});
afterEach(cleanup);

// SYNTHETIC result: the numbers are invented for the component only.
const group = (key?: string): Group => ({
  key, events: 3, sessions: 1,
  tokens: { samples: 2, input_total: 1500, input_uncached: 100, cache_read: 1400, cache_write: null, output_total: 20, reasoning_output: 5, missing: { cache_write: 2, reasoning_output: 1 } },
});
const at = (day: number, hour = 12) => new Date(2026, 0, day, hour).getTime();
const result: Result = {
  errors: [],
  roots: ["/r/app"],
  detail: {
    models: ["m1"],
    tools: ["Bash"],
    sessions: [{ id: "abcdefgh-1", provider: "claude", account: "claude", dir: "/r/app", branch: "main", version: "2.1" }],
    requests: [
      [0, at(1), 0, 0, 1000, 100, 900, null, 10, 5],
      [0, at(2), 0, 0, 500, 50, 450, null, 10, null],
    ],
    events: [[0, at(2), 0, -1], [0, at(2), 1, 0]],
  },
  runs: [{ provider: "claude", account: "claude", summary: { Files: 1, Corrupt: 2 } }],
  report: {
    totals: group(), by_day: [group("2026-01-01")], by_account: [group("claude/claude")], by_model: [group("unknown")],
    by_session: [{ ...group(), session_id: "i", source_session_id: "abcdefgh-1", provider: "claude", account: "claude", models: [] }],
    coverage: [{ provider: "claude", account: "claude", available: true, events: 3, sessions: 1, usage_samples: 2 }],
    quality: { undated_included: 0, cumulative_samples_not_summed: 0, usage_events_without_sample: 0, counter_resets: 0, unattributed_total_tokens: 0 },
  },
};

function pick(path: string) {
  const f = new File([JSON.stringify({ cwd: "/r/app" }) + "\n"], path.split("/").at(-1)!);
  Object.defineProperty(f, "webkitRelativePath", { value: path });
  fireEvent.change(screen.getByTestId("folder"), { target: { files: [f] } });
}

const none: Result = { ...result, detail: { models: [], tools: [], sessions: [], requests: [], events: [] } };
const tabs = () => within(screen.getByRole("navigation", { name: "Abas" })).getAllByRole("link").map((a) => a.textContent);
const go = (hash: string) =>
  act(async () => {
    location.hash = hash;
    dispatchEvent(new Event("hashchange"));
  });
const analyzeButton = () => screen.getByRole("button", { name: /^Ler pastas$/ }) as HTMLButtonElement;
const row = (table: string, key: string) => screen.getByRole("table", { name: table }).querySelector(`tr[data-row="${key}"]`)!;

async function analyzed(analyze: Parameters<typeof App>[0]["analyze"]) {
  render(<App analyze={analyze} />);
  pick(".claude/projects/-r-app/s.jsonl");
  await screen.findByRole("checkbox", { name: "/r/app" });
  fireEvent.click(analyzeButton());
}
const ok = (r: Result = result, state: Uint8Array | null = null) => vi.fn().mockImplementation(async () => ({ result: r, state }));

describe("without data", () => {
  it("has only the sources tab, and no filters", async () => {
    history.replaceState(null, "", "#comparar");
    render(<App analyze={vi.fn()} />);
    expect(tabs()).toEqual(["Fontes"]);
    expect(screen.queryByRole("button", { name: /^Analisar com IA$/ })).toBeNull();
    expect(location.hash).toBe("#fontes");
    for (const hash of ["#visao", "#comparar", "#ajustes", "#qualquer"]) {
      await go(hash);
      expect(location.hash).toBe("#fontes");
    }
    expect(screen.queryByRole("group", { name: "Filtros" })).toBeNull();
    expect(screen.getByText("Nenhuma pasta selecionada.")).toBeTruthy();
    expect(screen.getByText(/wsl\.localhost.*\.claude/)).toBeTruthy();
    expect(screen.getByText(/confiar no código/)).toBeTruthy();
    expect(analyzeButton().disabled).toBe(true);
    expect(analyzeButton().title).toBe("Selecione a pasta de logs no passo 1.");
    expect(screen.queryByRole("textbox")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "+ Adicionar projeto manualmente" }));
    expect(screen.getByRole("textbox")).toBeTruthy();
  });

  it("explains a folder without logs", async () => {
    render(<App analyze={vi.fn()} />);
    pick("x/auth.json");
    expect((await screen.findByRole("alert")).textContent).toContain("Nenhum log encontrado");
  });

  it("stays on the sources, with an explanation, when an analysis finds no usage", async () => {
    await analyzed(ok(none));
    await screen.findByText(/Nenhum registro de uso/);
    expect(tabs()).toEqual(["Fontes"]);
    expect(screen.queryByRole("button", { name: /^Analisar com IA$/ })).toBeNull();
    expect(location.hash).toBe("#fontes");
    expect(screen.getByRole("list", { name: "Lacunas" }).textContent).toContain("2 linhas ilegíveis");
  });
});

describe("with data", () => {
  it("shows every tab and opens the comparison, with A and B summed by day", async () => {
    const analyze = ok();
    await analyzed(analyze);
    await screen.findByRole("table", { name: "Indicadores" });
    expect(location.hash).toBe("#comparar");
    expect(tabs()).toEqual(["Visão geral", "Comparar A × B", "Consumo", "Sessões", "Avaliações", "Projetos", "Fontes", "Ajustes"]);
    expect(screen.getAllByRole("button", { name: /^Analisar com IA$/ })).toHaveLength(2);
    await go("#fontes");
    expect(screen.queryByRole("button", { name: /^Analisar com IA$/ })).toBeNull();
    expect(analyzeButton()).toBeTruthy();
    await go("#comparar");
    expect(screen.getAllByRole("button", { name: /^Analisar com IA$/ })).toHaveLength(2);
    expect(analyze.mock.calls[0][1]).toEqual(["/r/app"]);
    expect(analyze.mock.calls[0][2]).toEqual({ remember: false, state: undefined });

    const filters = screen.getByRole("group", { name: "Filtros" });
    expect(within(filters).queryByRole("combobox", { name: "Período" })).toBeNull();
    expect(within(filters).getByRole("combobox", { name: "Projeto" })).toBeTruthy();

    // Day × day is the default: the two last days with data.
    const heading = () => screen.getByRole("heading", { level: 1 }).textContent;
    const first = () => (screen.getByLabelText("Primeiro dia", { selector: "input" }) as HTMLInputElement).value;
    expect(screen.getByRole("button", { name: "Dia × Dia" }).getAttribute("aria-pressed")).toBe("true");
    expect(heading()).toMatch(/Em 02\/01.*50% menor.*em 01\/01.*Defina preços/);
    expect(Object.keys(localStorage)).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: "Primeiro dia: um dia antes" }));
    expect(first()).toBe("2025-12-31");
    expect(heading()).toMatch(/Em 02\/01.*31\/12\/2025.*Defina preços/);
    fireEvent.click(screen.getByRole("button", { name: "Primeiro dia: um dia depois" }));
    fireEvent.click(screen.getByRole("button", { name: "Trocar os dias" }));
    expect(heading()).toMatch(/Em 01\/01.*100% maior.*em 02\/01.*Defina preços/);
    expect(JSON.parse(localStorage.getItem("agentops.cmpDays")!)).toEqual({ a: "2026-01-02", b: "2026-01-01" });
    fireEvent.click(row("Dia a dia", "2026-01-02"));
    expect(JSON.parse(localStorage.getItem("agentops.cmpDays")!)).toEqual({ a: "2026-01-01", b: "2026-01-02" });
    expect(row("Dia a dia", "2026-01-02").querySelector('[data-col="d"]')!.textContent).toBe("-50%");

    fireEvent.click(screen.getByRole("button", { name: "Comparar períodos" }));
    fireEvent.click(screen.getByRole("button", { name: "Hoje × ontem" }));
    expect(heading()).toMatch(/Em 02\/01.*50% menor.*em 01\/01.*Defina preços/);
    expect(within(screen.getByRole("table", { name: "Indicadores" })).getByRole("columnheader", { name: "01/01" })).toBeTruthy();
    expect(within(screen.getByRole("table", { name: "Por projeto" })).getByRole("columnheader", { name: "02/01" })).toBeTruthy();
    const cell = (key: string, col: string) => row("Indicadores", key).querySelector(`[data-col="${col}"]`)!;
    expect(cell("total", "a").getAttribute("data-value")).toBe("1000");
    expect(cell("total", "b").getAttribute("data-value")).toBe("500");
    expect(cell("total", "d").className).toContain("better");
    expect(cell("write", "a").textContent).toBe("—"); // never zero
    expect(cell("sessions", "d").className).not.toMatch(/better|worse/);
    expect(JSON.parse(localStorage.getItem("agentops.cmp")!)).toEqual({ a1: "2026-01-01", a2: "2026-01-01", b1: "2026-01-02", b2: "2026-01-02" });
    fireEvent.click(screen.getByRole("button", { name: "Trocar A e B" }));
    expect(heading()).toMatch(/Em 01\/01.*100% maior.*em 02\/01.*Defina preços/);
    fireEvent.change(screen.getByLabelText("Fim de B"), { target: { value: "2026-01-02" } });
    expect(screen.getByTestId("sizes").textContent).toContain("tamanhos diferentes");
    expect(row("Por projeto", "/r/app").textContent).toContain("app");
  });

  it("applies the filters to the other tabs and hides them on sources and settings", async () => {
    await analyzed(ok());
    await screen.findByRole("table", { name: "Indicadores" });
    await go("#visao");
    expect(screen.getByRole("combobox", { name: "Período" })).toBeTruthy();
    expect(screen.getByText("Nenhum token no período e filtros escolhidos.")).toBeTruthy(); // fixtures are old
    fireEvent.change(screen.getByRole("combobox", { name: "Período" }), { target: { value: "all" } });
    expect(document.querySelector('[data-total="input_total"] [data-value]')!.getAttribute("data-value")).toBe("1500");
    await go("#consumo");
    expect(row("Por dia", "2026-01-02").querySelector('[data-field="cache_write"]')!.textContent).toBe("—");
    await go("#projetos");
    fireEvent.click(row("Projetos", "/r/app"));
    await go("#sessoes");
    expect((screen.getByRole("combobox", { name: "Projeto" }) as HTMLSelectElement).value).toBe("/r/app");
    await go("#nada");
    expect(screen.getByRole("link", { name: "Visão geral" }).getAttribute("aria-current")).toBe("page");
    for (const hash of ["#fontes", "#ajustes"]) {
      await go(hash);
      expect(screen.queryByRole("group", { name: "Filtros" })).toBeNull();
    }
  });

  it("opens a session, keeps its rating and estimates the cost from the prices", async () => {
    await analyzed(ok());
    await screen.findByRole("table", { name: "Indicadores" });
    await go("#sessoes");
    fireEvent.change(screen.getByRole("combobox", { name: "Período" }), { target: { value: "all" } });
    fireEvent.click(row("Sessões", "claude/claude/abcdefgh-1"));
    const dialog = screen.getByRole("dialog");
    expect(dialog.textContent).toContain("Bash");
    expect(dialog.textContent).toContain("branch main");
    fireEvent.click(within(dialog).getByRole("button", { name: "4 estrelas" }));
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Nota pessoal" }), { target: { value: "boa" } });
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(JSON.parse(localStorage.getItem("agentops.ratings")!)["claude/claude/abcdefgh-1"]).toEqual({ v: 4, note: "boa" });
    await go("#avaliacoes");
    expect(screen.getByTestId("per-prompt").textContent).toMatch(/1,5\smil/);
    await go("#ajustes");
    fireEvent.change(screen.getByRole("spinbutton", { name: "Output de m1" }), { target: { value: "50000" } });
    await go("#visao");
    expect(screen.getAllByText("US$ 1,00*").length).toBeGreaterThan(0);
  });

  it("stores nothing without opt-in; with it, hands the state back, restores and erases", async () => {
    const analyze = ok(result, new Uint8Array([1, 2, 3]));
    await analyzed(analyze);
    await screen.findByRole("table", { name: "Indicadores" });
    expect(await load()).toBeUndefined();
    expect(Object.keys(localStorage)).toEqual([]);

    await go("#fontes");
    fireEvent.click(screen.getByRole("checkbox", { name: "Lembrar neste navegador" }));
    fireEvent.click(analyzeButton());
    await screen.findByText(/Lembrado neste navegador/);
    expect(location.hash).toBe("#fontes"); // only the first result moves
    expect(Array.from((await loadState())!)).toEqual([1, 2, 3]);

    analyze.mockResolvedValueOnce({ result, state: null }); // nothing changed: the stored state stays
    fireEvent.click(analyzeButton());
    await waitFor(() => expect(analyze).toHaveBeenCalledTimes(3));
    await screen.findByText(/Lembrado neste navegador/);
    expect(analyze.mock.calls[2][2].remember).toBe(true);
    expect(Array.from(analyze.mock.calls[2][2].state)).toEqual([1, 2, 3]);

    cleanup();
    history.replaceState(null, "", "#fontes");
    render(<App analyze={vi.fn()} />);
    await screen.findByText(/Resultado salvo neste navegador em/);
    expect(location.hash).toBe("#comparar");
    expect(tabs()).toHaveLength(8);

    localStorage.setItem("agentops.prices", "{}");
    await go("#ajustes");
    fireEvent.click(screen.getByRole("button", { name: "Apagar dados lembrados" }));
    expect(tabs()).toEqual(["Fontes"]);
    expect(location.hash).toBe("#fontes");
    await screen.findByText("Dados locais apagados.");
    expect(await loadState()).toBeUndefined();
    expect(Object.keys(localStorage)).toEqual([]);
    expect(screen.queryByRole("list", { name: "Cobertura" })).toBeNull();
  });

  it("asks for a new analysis when the stored result is from an older page, and lets it be erased", async () => {
    await save({ errors: [] } as unknown as Result, null);
    render(<App analyze={vi.fn()} />);
    await screen.findByText(/versão anterior/);
    expect(tabs()).toEqual(["Fontes"]);
    fireEvent.click(screen.getByRole("button", { name: "Apagar dados lembrados" }));
    await screen.findByText("Dados locais apagados.");
    expect(await load()).toBeUndefined();
  });
});

describe("analysis", () => {
  it("shows stage, progress bar and elapsed time while analyzing, then 100%", async () => {
    let finish!: () => void;
    let report!: (p: Progress) => void;
    const counts = { filesTotal: 4, bytesTotal: 8e6 };
    const analyze = vi.fn().mockImplementation((_s, _r, _m, progress: (p: Progress) => void) => {
      report = progress;
      progress({ phase: "claude", account: "claude", filesDone: 0, bytesDone: 0, ...counts });
      return new Promise((ok) => (finish = () => ok({ result, state: null })));
    });
    render(<App analyze={analyze} />);
    pick(".claude/projects/-r-app/s.jsonl");
    await screen.findByRole("checkbox", { name: "/r/app" });
    vi.useFakeTimers();
    try {
      fireEvent.click(screen.getByRole("button", { name: /^Ler pastas$/ }));
      await act(() => vi.advanceTimersByTimeAsync(1000));
      expect((screen.getByRole("button", { name: "Analisando…" }) as HTMLButtonElement).disabled).toBe(true);
      expect(screen.getByText("Analisando os logs (Claude, conta claude)…")).toBeTruthy();
      const bar = () => screen.getByRole("progressbar", { name: "Progresso da análise", hidden: true }) as HTMLProgressElement;
      expect(bar().value).toBe(0);
      expect(screen.getByText("1 s")).toBeTruthy();
      expect(screen.queryByText(/levar minutos/)).toBeNull();
      await act(() => vi.advanceTimersByTimeAsync(4000));
      expect(screen.getByText("5 s")).toBeTruthy();
      expect(screen.getByText(/levar minutos/)).toBeTruthy();
      act(() => report({ phase: "claude", account: "claude", filesDone: 1, bytesDone: 2e6, ...counts }));
      expect(bar().value).toBe(25);
      expect(bar().parentElement!.textContent).toBe("25% · arquivo 2 de 4 · 2 de 8 MB · cerca de 15 s restantes");
      await act(async () => finish());
      expect(document.querySelector(".spinner")).toBeNull();
      expect(screen.getByRole("button", { name: /^Ler pastas$/, hidden: true })).toBeTruthy();
      expect(bar().value).toBe(100);
      expect(bar().parentElement!.textContent).toContain("arquivo 4 de 4 · 8 de 8 MB");
    } finally {
      vi.useRealTimers();
    }
  });

  it("warns before analyzing a very large selection", async () => {
    render(<App analyze={vi.fn()} />);
    const f = new File(['{"cwd":"/r/app"}\n'], "s.jsonl");
    Object.defineProperty(f, "webkitRelativePath", { value: ".claude/projects/-r-app/s.jsonl" });
    Object.defineProperty(f, "size", { value: 2.2e9 });
    fireEvent.change(screen.getByTestId("folder"), { target: { files: [f] } });
    expect((await screen.findByTestId("large")).textContent).toContain("2.200 MB");
  });

  it("needs a root and reports a failed analysis", async () => {
    render(<App analyze={vi.fn().mockRejectedValue(new Error("boom"))} />);
    pick(".claude/projects/-r-app/s.jsonl");
    const box = await screen.findByRole("checkbox", { name: "/r/app" });
    fireEvent.click(box);
    expect((screen.getByRole("button", { name: /^Ler pastas$/ }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(box);
    fireEvent.click(screen.getByRole("button", { name: /^Ler pastas$/ }));
    expect((await screen.findByRole("alert")).textContent).toContain("boom");
  });
});

describe("export and conversation", () => {
  const SECRET = "TEXTO-DE-CONVERSA";
  const reader = () =>
    vi.fn().mockImplementation(async (_selection, refs: { provider: string; account: string; id: string }[]) => ({
      sessions: refs.map((r) => ({ ...r, found: true, omitted: 2, messages: [{ role: "user", text: `${SECRET} pergunta`, cut: 9 }, { role: "tool", tool: "Bash", text: `${SECRET} ls` }] })),
    }));
  const preview = () => screen.getByLabelText("Prévia do Markdown").textContent!;
  const stored = async () => JSON.stringify([await load(), Array.from((await loadState()) ?? []), { ...localStorage }, { ...sessionStorage }]);

  async function opened(read: ReturnType<typeof reader>, fixture = result) {
    render(<App analyze={ok(fixture, new Uint8Array([1]))} reader={read} />);
    pick(".claude/projects/-r-app/abcdefgh-1.jsonl");
    await screen.findByRole("checkbox", { name: "/r/app" });
    fireEvent.click(screen.getByRole("checkbox", { name: "Lembrar neste navegador" }));
    fireEvent.click(analyzeButton());
    await screen.findByRole("table", { name: "Indicadores" });
  }

  const exportDialog = () => screen.getByRole("dialog", { name: /^Analisar com IA$/ });
  const options = () => fireEvent.click(within(exportDialog()).getByText("Mais opções"));
  const button = (name: string) => within(exportDialog()).getByRole("button", { name }) as HTMLButtonElement;
  const selectConversation = () => {
    fireEvent.click(within(exportDialog()).getByRole("checkbox", { name: "Incluir as conversas" }));
    fireEvent.click(within(exportDialog()).getByRole("checkbox", { name: /claude\/claude\/abcdefgh-1/ }));
  };
  const confirm = () => within(exportDialog()).findByRole("checkbox", { name: /Confirmo/ });
  const choose = (name: string, value: string) => fireEvent.change(within(exportDialog()).getByRole("combobox", { name }), { target: { value } });

  it("filters today and a custom interval, and blocks invalid dates", async () => {
    const today = new Date();
    const yesterday = new Date(today.getFullYear(), today.getMonth(), today.getDate() - 1, 12);
    const key = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
    const fixture: Result = { ...result, detail: { ...result.detail!, requests: result.detail!.requests.map((r, i) => [r[0], i ? today.getTime() : yesterday.getTime(), ...r.slice(2)] as typeof r) } };
    await opened(reader(), fixture);
    fireEvent.click(screen.getAllByRole("button", { name: /^Analisar com IA$/ })[0]);
    options();
    choose("Período do export", "today");
    expect(preview()).toContain("| Input total | 500 |");
    choose("Período do export", "custom");
    const from = within(exportDialog()).getByLabelText("De") as HTMLInputElement;
    const to = within(exportDialog()).getByLabelText("Até") as HTMLInputElement;
    const sixDaysAgo = new Date(today.getFullYear(), today.getMonth(), today.getDate() - 6);
    expect([from.value, to.value]).toEqual([key(sixDaysAgo), key(today)]);
    fireEvent.change(from, { target: { value: key(yesterday) } });
    fireEvent.change(to, { target: { value: key(yesterday) } });
    expect(preview()).toContain("| Input total | 1.000 |");
    fireEvent.change(from, { target: { value: key(today) } });
    expect(within(exportDialog()).getByRole("alert").textContent).toContain("De deve ser anterior ou igual a Até");
    expect(button("Copiar").disabled).toBe(true);
    expect(button("Claude").disabled).toBe(true);
  });

  it("selects and clears all listed sessions, including the partial state", async () => {
    const fixture: Result = { ...result, detail: { ...result.detail!, sessions: [...result.detail!.sessions, { ...result.detail!.sessions[0], id: "second" }], requests: [...result.detail!.requests, [1, at(2), 0, 0, 100, 50, 50, null, 10, null]] } };
    await opened(reader(), fixture);
    fireEvent.click(screen.getAllByRole("button", { name: /^Analisar com IA$/ })[0]);
    options();
    choose("Período do export", "all");
    fireEvent.click(within(exportDialog()).getByRole("checkbox", { name: "Incluir as conversas" }));
    const all = within(exportDialog()).getByRole("checkbox", { name: "Selecionar todas" }) as HTMLInputElement;
    const first = within(exportDialog()).getByRole("checkbox", { name: /claude\/claude\/abcdefgh-1/ }) as HTMLInputElement;
    const second = within(exportDialog()).getByRole("checkbox", { name: /claude\/claude\/second/ }) as HTMLInputElement;
    fireEvent.click(first);
    expect(all.indeterminate).toBe(true);
    fireEvent.click(all);
    expect([first.checked, second.checked, all.checked, all.indeterminate]).toEqual([true, true, true, false]);
    fireEvent.click(all);
    expect([first.checked, second.checked, all.checked]).toEqual([false, false, false]);
  });

  it("opens with metrics only, then exports explicitly selected conversations after confirmation", async () => {
    const read = reader();
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    await opened(read);
    await go("#visao");
    expect(screen.getAllByRole("button", { name: /^Analisar com IA$/ })).toHaveLength(2); // header and tab
    fireEvent.click(screen.getAllByRole("button", { name: /^Analisar com IA$/ })[1]);
    options();
    choose("Período do export", "all");
    const box = within(exportDialog()).getByRole("checkbox", { name: "Incluir as conversas" }) as HTMLInputElement;
    expect(box.checked).toBe(false);
    expect(read).not.toHaveBeenCalled();
    expect(preview()).not.toContain(SECRET);
    selectConversation();
    expect(exportDialog().textContent).toContain("sai no arquivo");
    await waitFor(() => expect(preview()).toContain(`${SECRET} pergunta`));
    expect(preview()).toContain("| Input total | 1.500 |");
    expect(preview()).toContain("Ferramenta: Bash");
    const [selection, refs, limits] = read.mock.calls.at(-1)!;
    expect(selection.roots).toEqual(["/r/app"]);
    expect(refs).toEqual([{ provider: "claude", account: "claude", id: "abcdefgh-1" }]);
    expect(limits).toEqual({ message_chars: 20000, total_bytes: 20 << 20, tools: true, tool_names_only: true, main_only: true });
    expect(within(exportDialog()).getByTestId("estimate").textContent).toMatch(/1 sessão com conversa, de 1 · tamanho estimado .* um arquivo \.md/);

    expect(button("Copiar").disabled).toBe(true);
    expect(button("Baixar .md").disabled).toBe(true);
    fireEvent.click(await confirm());
    expect(button("Baixar .md").disabled).toBe(false);
    fireEvent.click(button("Copiar"));
    await within(exportDialog()).findByText("Copiado.");
    expect(writeText).toHaveBeenCalledWith(preview());

    // Another limit: read again and confirm again.
    choose("Por mensagem", "2000");
    await waitFor(() => expect(read.mock.calls.at(-1)![2].message_chars).toBe(2000));
    expect(((await confirm()) as HTMLInputElement).checked).toBe(false);
    expect(button("Copiar").disabled).toBe(true);

    // Without the conversations: metrics only, nothing to confirm.
    fireEvent.click(within(exportDialog()).getByRole("checkbox", { name: "Incluir as conversas" }));
    expect(preview()).not.toContain(SECRET);
    expect(button("Copiar").disabled).toBe(false);
    expect(await stored()).not.toContain(SECRET);
    fireEvent.keyDown(window, { key: "Escape" });
    expect(document.body.textContent).not.toContain(SECRET);
  });

  it("saves the edited question and uses it in the export", async () => {
    await opened(reader());
    fireEvent.click(screen.getAllByRole("button", { name: /^Analisar com IA$/ })[0]);
    fireEvent.click(within(exportDialog()).getByRole("button", { name: "editar pergunta" }));
    fireEvent.change(within(exportDialog()).getByRole("textbox", { name: "Pergunta" }), { target: { value: "Minha pergunta personalizada?" } });
    expect(preview().startsWith("Minha pergunta personalizada?")).toBe(true);
    fireEvent.keyDown(window, { key: "Escape" });
    fireEvent.click(screen.getAllByRole("button", { name: /^Analisar com IA$/ })[0]);
    expect(preview().startsWith("Minha pergunta personalizada?")).toBe(true);
    expect(JSON.parse(localStorage.getItem("agentops.analysisQuestion")!)).toBe("Minha pergunta personalizada?");
  });

  it("offers a zip above the file limit and copies the summary only", async () => {
    const read = vi.fn().mockImplementation(async (_s, refs: object[]) => ({
      sessions: refs.map((r) => ({ ...r, found: true, messages: Array.from({ length: 20 }, () => ({ role: "user", text: `${SECRET} ${"x".repeat(60_000)}` })) })),
    }));
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    await opened(read);
    fireEvent.click(screen.getAllByRole("button", { name: /^Analisar com IA$/ })[0]);
    options();
    choose("Período do export", "all");
    selectConversation();
    fireEvent.click(await confirm());
    expect(button("Baixar .zip")).toBeTruthy();
    fireEvent.click(button("Copiar resumo"));
    await within(exportDialog()).findByText("Copiado.");
    expect(writeText.mock.calls[0][0]).toContain("## Totais");
    expect(writeText.mock.calls[0][0]).not.toContain(SECRET);
  });

  it("starts with the compared days when opened over the comparison", async () => {
    const read = reader();
    await opened(read);
    localStorage.setItem("agentops.cmpDays", JSON.stringify({ a: "2026-01-02", b: "2025-12-31" }));
    fireEvent.click(screen.getAllByRole("button", { name: /^Analisar com IA$/ })[0]);
    options();
    expect((within(exportDialog()).getByRole("combobox", { name: "Período do export" }) as HTMLSelectElement).value).toBe("compared");
    expect(read).not.toHaveBeenCalled();
    expect(preview()).toContain("Dias comparados: 2026-01-02 e 2025-12-31");
    expect(preview()).toContain("| Input total | 500 |");
  });

  it("exports one session from its dialog and returns to it", async () => {
    const read = reader();
    await opened(read);
    await go("#sessoes");
    fireEvent.change(screen.getByRole("combobox", { name: "Período" }), { target: { value: "all" } });
    fireEvent.click(row("Sessões", "claude/claude/abcdefgh-1"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: /^Analisar com IA$/ }));
    options();
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(within(exportDialog()).queryByRole("combobox", { name: "Período do export" })).toBeNull();
    selectConversation();
    await confirm();
    expect(read.mock.calls[0][1]).toEqual([{ provider: "claude", account: "claude", id: "abcdefgh-1" }]);
    expect(preview()).toContain("Uma sessão, inteira");
    expect(preview()).toContain(`${SECRET} pergunta`);
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.getByRole("dialog", { name: "Sessão abcdefgh-1" })).toBeTruthy();
  });

  it("shows the conversation of a session on demand and keeps nothing", async () => {
    const read = reader();
    await opened(read);
    await go("#sessoes");
    fireEvent.change(screen.getByRole("combobox", { name: "Período" }), { target: { value: "all" } });
    fireEvent.click(row("Sessões", "claude/claude/abcdefgh-1"));
    const dialog = screen.getByRole("dialog");
    expect(read).not.toHaveBeenCalled();
    fireEvent.click(within(dialog).getByRole("button", { name: "Conversa" }));
    await within(dialog).findByText(`${SECRET} pergunta`);
    expect(dialog.textContent).toContain("Bash");
    expect(dialog.textContent).toContain("truncado: 9 bytes omitidos");
    expect(dialog.textContent).toContain("2 mensagens omitidas");
    expect(read.mock.calls[0][2]).toMatchObject({ tools: true, main_only: false });
    expect(await stored()).not.toContain(SECRET);
    fireEvent.keyDown(window, { key: "Escape" });
    expect(document.body.textContent).not.toContain(SECRET);
  });

  it("asks to select the folder again after a reload", async () => {
    await save(result, new Uint8Array([1]));
    const read = reader();
    render(<App analyze={vi.fn()} reader={read} />);
    await screen.findByRole("table", { name: "Indicadores" });
    await go("#sessoes");
    fireEvent.change(screen.getByRole("combobox", { name: "Período" }), { target: { value: "all" } });
    fireEvent.click(row("Sessões", "claude/claude/abcdefgh-1"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Conversa" }));
    expect(screen.getByRole("dialog").textContent).toContain("Selecione a pasta de novo em Fontes");
    fireEvent.keyDown(window, { key: "Escape" });
    fireEvent.click(screen.getByRole("button", { name: /^Analisar com IA$/ }));
    options();
    fireEvent.change(screen.getByRole("combobox", { name: "Período do export" }), { target: { value: "all" } });
    fireEvent.click(within(exportDialog()).getByRole("checkbox", { name: "Incluir as conversas" }));
    expect(screen.getByRole("dialog").textContent).toContain("Selecione a pasta de novo em Fontes");
    expect(screen.getByRole("dialog").textContent).toContain("O export leva só as métricas");
    expect(preview()).toContain("Conversas não incluídas");
    expect((screen.getByRole("button", { name: "Baixar .md" }) as HTMLButtonElement).disabled).toBe(false);
    expect(read).not.toHaveBeenCalled();
  });
});
