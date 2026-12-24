import * as React from "react";
import { ApiError } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ErrorBox, Field } from "@/components/ui/misc";

/** Confirms a sensitive change with the account's password. */
export function PasswordPrompt({ label, onSubmit, needsPassword, danger }: {
  label: string; onSubmit: (pw: string) => Promise<void>; needsPassword: boolean; danger?: boolean;
}) {
  const [pw, setPw] = React.useState("");
  const [err, setErr] = React.useState<string | null>(null);
  const [busy, setBusy] = React.useState(false);
  return (
    <form
      className="grid gap-3"
      onSubmit={async (e) => {
        e.preventDefault(); setBusy(true); setErr(null);
        try { await onSubmit(pw); }
        catch (x) { setErr(x instanceof ApiError ? (Object.values(x.fields)[0] ?? x.message) : String(x)); }
        finally { setBusy(false); }
      }}
    >
      {err && <ErrorBox error={new Error(err)} />}
      {needsPassword ? (
        <Field label="Confirm with your password" htmlFor="pp_pw">
          <Input id="pp_pw" type="password" autoComplete="current-password" value={pw} onChange={(e) => setPw(e.target.value)} autoFocus />
        </Field>
      ) : (
        <p className="text-sm text-muted-foreground">Your account has no password; this works within 10 minutes of signing in. Sign out and in again if it's refused.</p>
      )}
      <Button type="submit" variant={danger ? "destructive" : "default"} disabled={busy}>{label}</Button>
    </form>
  );
}
