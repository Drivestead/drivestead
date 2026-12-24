import * as React from "react";
import { useForm } from "react-hook-form";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, KeyRound, Pencil, Trash2, X } from "lucide-react";
import { applyFieldErrors, del, get, patch } from "@/lib/api";
import { date, dateTime } from "@/lib/format";
import { passkeysSupported, registerPasskey } from "@/lib/passkey";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { ALIGNED_FIELD_SM, ErrorBox, Field, Loading, Notice } from "@/components/ui/misc";
import { PasswordPrompt } from "./PasswordPrompt";

type Passkey = { id: number; name: string; created_at: number; last_used_at: number | null };

export function PasskeysCard() {
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["passkeys"], queryFn: () => get<{ available: boolean; passkeys: Passkey[] }>("api/account/passkeys") });
  const [editing, setEditing] = React.useState<number | null>(null);
  const [err, setErr] = React.useState<unknown>(null);
  const [added, setAdded] = React.useState(false);
  const { register, handleSubmit, setError, reset, formState } = useForm({ defaultValues: { name: "", password: "" } });
  const refresh = () => qc.invalidateQueries({ queryKey: ["passkeys"] });
  const list = q.data?.passkeys ?? [];

  const add = handleSubmit(async (v) => {
    setErr(null); setAdded(false);
    try {
      await registerPasskey(v.password, v.name);
      reset(); setAdded(true); void refresh();
    } catch (e) {
      const m = applyFieldErrors(e, setError);
      if (m) setErr(new Error(m));
    }
  });
  const [removing, setRemoving] = React.useState<Passkey | null>(null);
  const remove = async (password: string) => {
    if (!removing) return;
    await del(`api/account/passkeys/${removing.id}`, { password });
    setRemoving(null); setErr(null); setAdded(false); void refresh();
  };

  // Nothing to offer (single sign-on account, or this address can't use them).
  if (q.data && !q.data.available && list.length === 0) return null;
  return (
    <Card>
      <CardHeader><CardTitle>Passkeys</CardTitle></CardHeader>
      <CardContent className="grid gap-3 text-sm">
        <p className="text-muted-foreground">
          Sign in with Face ID, a fingerprint or your device's PIN instead of typing a password and code. Optional: your
          password and two-factor settings keep working.
        </p>
        {err != null && <ErrorBox error={err} />}
        {added && <Notice>Passkey added.</Notice>}
        {q.isLoading ? <Loading /> : (
          <ul className="divide-y">
            {list.map((p) => (
              <li key={p.id} className="flex items-start gap-3 py-2">
                <KeyRound className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden />
                <div className="min-w-0 flex-1">
                  {editing === p.id ? <Rename passkey={p} onDone={() => { setEditing(null); void refresh(); }} />
                    : <div className="truncate font-medium">{p.name}</div>}
                  <div className="text-xs text-muted-foreground">
                    Added {date(p.created_at)} · {p.last_used_at ? `last used ${dateTime(p.last_used_at)}` : "not used yet"}
                  </div>
                </div>
                {editing !== p.id && (
                  <div className="flex shrink-0 gap-1">
                    <Button variant="ghost" size="icon" aria-label={`Rename ${p.name}`} onClick={() => setEditing(p.id)}><Pencil /></Button>
                    <Button variant="ghost" size="icon" aria-label={`Remove ${p.name}`} onClick={() => setRemoving(p)}><Trash2 /></Button>
                  </div>
                )}
              </li>
            ))}
          </ul>
        )}
        {q.data?.available && (passkeysSupported() ? (
          <form onSubmit={add} className="grid gap-3 sm:grid-cols-[1fr_1fr_auto] sm:gap-y-1.5" noValidate>
            <Field label="Name (optional)" htmlFor="pk_name" className={ALIGNED_FIELD_SM} error={formState.errors.name?.message}>
              <Input id="pk_name" maxLength={80} placeholder="My phone" {...register("name")} />
            </Field>
            <Field label="Current password" htmlFor="pk_pw" className={ALIGNED_FIELD_SM} error={formState.errors.password?.message}>
              <Input id="pk_pw" type="password" autoComplete="current-password" {...register("password", { required: "Enter your password" })} />
            </Field>
            <Button type="submit" disabled={formState.isSubmitting} className="sm:col-start-3 sm:row-start-2"><KeyRound /> Add passkey</Button>
          </form>
        ) : <Notice>This browser doesn't support passkeys.</Notice>)}
      </CardContent>
      <Dialog open={removing !== null} onClose={() => setRemoving(null)} title="Remove passkey">
        <div className="grid gap-3">
          <p className="text-sm"><strong>{removing?.name}</strong> can no longer sign in. You may also want to delete it from that device's password manager.</p>
          {/* Passkeys are only for accounts with a password. */}
          <PasswordPrompt label="Remove passkey" danger needsPassword onSubmit={remove} />
        </div>
      </Dialog>
    </Card>
  );
}

function Rename({ passkey, onDone }: { passkey: Passkey; onDone: () => void }) {
  const { register, handleSubmit, setError, formState } = useForm({ defaultValues: { name: passkey.name } });
  const [err, setErr] = React.useState<string | null>(null);
  const submit = handleSubmit(async ({ name }) => {
    setErr(null);
    try {
      await patch(`api/account/passkeys/${passkey.id}`, { name });
      onDone();
    } catch (e) {
      const m = applyFieldErrors(e, setError);
      if (m) setErr(m);
    }
  });
  return (
    <form onSubmit={submit} className="grid gap-1" noValidate>
      <div className="flex gap-1">
        <Input aria-label="Passkey name" maxLength={80} autoFocus {...register("name", { required: true })} />
        <Button type="submit" size="icon" aria-label="Save name" disabled={formState.isSubmitting}><Check /></Button>
        <Button type="button" variant="ghost" size="icon" aria-label="Cancel" onClick={onDone}><X /></Button>
      </div>
      {(formState.errors.name?.message || err) && <p className="text-xs text-destructive">{formState.errors.name?.message ?? err}</p>}
    </form>
  );
}
