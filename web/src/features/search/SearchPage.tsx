import * as React from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router";
import { Bell, Car, FileText, Fuel, Receipt, Search, ShieldCheck, Sparkles, TriangleAlert, Wrench } from "lucide-react";
import { get } from "@/lib/api";
import { civilDate } from "@/lib/format";
import { Input } from "@/components/ui/input";
import { EmptyState, ErrorBox, Loading, PageHeader } from "@/components/ui/misc";

type Result = {
  type: "vehicle" | "service" | "upgrade" | "expense" | "fuel" | "reminder" | "warranty" | "document" | "issue";
  id: number;
  vehicle_id: number;
  vehicle_name: string;
  title: string;
  detail: string;
  date: string;
};

// Where each kind of result lives on the vehicle page.
const KINDS: Record<Result["type"], { label: string; tab: string; icon: typeof Car }> = {
  vehicle: { label: "Vehicle", tab: "overview", icon: Car },
  service: { label: "Service", tab: "service", icon: Wrench },
  upgrade: { label: "Upgrade", tab: "upgrades", icon: Sparkles },
  expense: { label: "Expense", tab: "expenses", icon: Receipt },
  fuel: { label: "Fuel", tab: "fuel", icon: Fuel },
  reminder: { label: "Scheduled", tab: "schedule", icon: Bell },
  warranty: { label: "Warranty", tab: "warranties", icon: ShieldCheck },
  issue: { label: "Issue", tab: "issues", icon: TriangleAlert },
  document: { label: "Document", tab: "documents", icon: FileText },
};

function useDebounced(value: string, ms: number) {
  const [out, setOut] = React.useState(value);
  React.useEffect(() => {
    const t = window.setTimeout(() => setOut(value), ms);
    return () => window.clearTimeout(t);
  }, [value, ms]);
  return out;
}

export function SearchPage() {
  const [params, setParams] = useSearchParams();
  const [text, setText] = React.useState(params.get("q") ?? "");
  const q = useDebounced(text.trim(), 300);
  const ready = q.length >= 2;

  // Kept in the address, so Back from a result returns to the same search.
  React.useEffect(() => {
    if ((params.get("q") ?? "") !== q) setParams(q ? { q } : {}, { replace: true });
  }, [q, params, setParams]);

  const search = useQuery({
    queryKey: ["search", q],
    queryFn: () => get<{ results: Result[]; total: number }>(`api/search?q=${encodeURIComponent(q)}`),
    enabled: ready,
    placeholderData: keepPreviousData,
    staleTime: 0,
  });
  const results = ready ? search.data?.results : undefined;

  return (
    <>
      <PageHeader title="Search" />
      <Input type="search" autoFocus value={text} maxLength={100} onChange={(e) => setText(e.target.value)}
        aria-label="Search all vehicles" placeholder="Service, part, shop, note…" />
      <div className="mt-4" aria-live="polite">
        {!ready ? (
          <EmptyState icon={<Search className="size-8" />} title="Search all your vehicles">
            Services, parts, shops, upgrades, expenses, fill-ups, warranties, issues, documents and notes.
          </EmptyState>
        ) : search.error ? (
          <ErrorBox error={search.error} />
        ) : !results ? (
          <Loading />
        ) : results.length === 0 ? (
          <EmptyState icon={<Search className="size-8" />} title="Nothing found">Try fewer or shorter words.</EmptyState>
        ) : (
          <>
            <p className="mb-2 text-sm text-muted-foreground">
              {search.data!.total > results.length
                ? `Showing the newest ${results.length} of ${search.data!.total} matches. Add a word to narrow it down.`
                : `${results.length} ${results.length === 1 ? "match" : "matches"}`}
            </p>
            <ul className="divide-y border-t">
              {results.map((r) => {
                const k = KINDS[r.type];
                return (
                  <li key={`${r.type}-${r.id}`}>
                      <Link to={`/vehicles/${r.vehicle_id}${k.tab === "overview" ? "" : `?tab=${k.tab}`}`}
                        className="flex -mx-2 gap-3 rounded-md px-2 py-3 hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
                        <k.icon className="mt-0.5 size-5 shrink-0 text-muted-foreground" />
                        <span className="min-w-0 break-words">
                          <span className="block font-medium">{r.title}</span>
                          <span className="block text-sm text-muted-foreground">
                            {[k.label, r.type !== "vehicle" && r.vehicle_name, r.date && civilDate(r.date)].filter(Boolean).join(", ")}
                          </span>
                          {r.detail && <span className="block text-sm">{r.detail}</span>}
                        </span>
                      </Link>
                  </li>
                );
              })}
            </ul>
          </>
        )}
      </div>
    </>
  );
}
