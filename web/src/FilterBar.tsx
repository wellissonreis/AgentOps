import type { Filters, Meta } from "./api";

export function FilterBar({ meta, filters, onChange }: { meta: Meta; filters: Filters; onChange: (f: Filters) => void }) {
  const project = meta.projects.find((p) => p.slug === (filters.project || meta.project));
  const sources = project?.sources ?? [];
  const select = (name: keyof Filters, label: string, options: string[], all = "todos") => (
    <label>
      {label}
      <select value={filters[name]} onChange={(e) => onChange({ ...filters, [name]: e.target.value })}>
        <option value="">{all}</option>
        {options.map((o) => <option key={o} value={o}>{o}</option>)}
      </select>
    </label>
  );
  const date = (name: "from" | "to", label: string) => (
    <label>
      {label}
      <input type="date" value={filters[name]} onChange={(e) => onChange({ ...filters, [name]: e.target.value })} />
    </label>
  );
  const custom = Boolean(filters.from || filters.to);
  return (
    <form className="filters" aria-label="filtros" onSubmit={(e) => e.preventDefault()}>
      {meta.projects.length > 1 ? (
        select("project", "projeto", meta.projects.map((p) => p.slug), meta.projects[0].slug)
      ) : (
        <label>
          projeto
          <strong>{meta.project}</strong>
        </label>
      )}
      <label>
        período
        <select
          value={custom ? "custom" : filters.period}
          onChange={(e) => onChange({ ...filters, period: e.target.value, from: "", to: "" })}
        >
          {custom && <option value="custom">datas abaixo</option>}
          <option value="today">hoje</option>
          <option value="yesterday">ontem</option>
          <option value="7d">7 dias</option>
          <option value="30d">30 dias</option>
          <option value="all">tudo</option>
        </select>
      </label>
      {date("from", "de")}
      {date("to", "até")}
      {select("provider", "provedor", [...new Set(sources.map((s) => s.provider))])}
      {select("account", "conta", [...new Set(sources.map((s) => s.account))])}
      {select("model", "modelo", meta.models)}
      {select("agent", "agente", meta.agents)}
    </form>
  );
}
