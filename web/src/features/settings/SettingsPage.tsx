import { loadError } from "@/lib/loadError";
import { LegalNotice } from "@/components/layout/LegalNotice";
import { APP_NAME } from "@/lib/brand";
import { reminderWindows } from "@/lib/payloads";
import * as React from "react";
import { useForm } from "react-hook-form";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router";
import QRCode from "qrcode";
import { Archive, CalendarClock, Car, Check, Download, Fuel, KeyRound, LogIn, LogOut, Mail, MonitorSmartphone, Palette, Pencil, Plug, Receipt, Ruler, ShieldCheck, Smartphone, Trash2, UserRound, Wrench, X } from "lucide-react";
import { ApiError, apiUrl, applyFieldErrors, del, get, patch, post, put } from "@/lib/api";
import { dataKeys, useExpenseCategories, useFuelDefaults, useServiceTypes } from "@/lib/queries";
import { clockTime, date, dateTime, duration } from "@/lib/format";
import { useShown } from "@/lib/features";
import type { Accent, Me, User } from "@/lib/types";
import { showAccent } from "@/components/layout/theme";
import { useAuthConfig, useMe, useUser } from "@/features/auth/auth";
import { Button } from "@/components/ui/button";
import { TitledBox } from "@/components/ui/titled-box";
import { Dialog, useConfirm } from "@/components/ui/dialog";
import { Checkbox, Input, Select } from "@/components/ui/input";
import { Badge, ErrorBox, Field, Loading, Notice, PageHeader, Spinner, Tabs } from "@/components/ui/misc";
import { ImportCard } from "./ImportCard";
import { NotificationsCard } from "./NotificationsCard";
import { ConnectedAppList, useConnectedApps } from "@/features/connect/ConnectedApps";
import { PasskeysCard } from "./PasskeysCard";
import { PasswordPrompt } from "./PasswordPrompt";

type Tab = "profile" | "security" | "preferences" | "data";

export function SettingsPage() {
  const [params] = useSearchParams();
  const shown = useShown();
  const [tab, setTab] = React.useState<Tab>(params.get("tab") === "security" ? "security" : "profile");
  return (
    <>
      <PageHeader title="Settings" tabs={
        <Tabs<Tab>
          value={tab}
          onChange={setTab}
          tabs={[
            { value: "profile", label: "Profile" },
            { value: "security", label: "Security" },
            { value: "preferences", label: "Preferences" },
            { value: "data", label: "Data" },
          ]}
        />
      } />
      <div className={`grid grid-cols-[minmax(0,1fr)] gap-4 ${tab === "profile" ? "lg:grid-cols-3" : "lg:grid-cols-2"}`}>
        {tab === "profile" && <><UsernameCard /><EmailCard /><PasswordCard /></>}
        {tab === "security" && <><MFACard /><PasskeysCard /><ConnectedAppsCard /><IdentitiesCard /><TrustedDevicesCard /><SessionsCard /></>}
        {tab === "preferences" && <><PreferencesCard /><NotificationsCard /></>}
        {tab === "data" && <><ImportCard /><ExportCard /><ServiceTypesCard />{shown("expenses") && <ExpenseCategoriesCard />}<QuickPickCard /></>}
      </div>
      <LegalNotice className="mt-6" />
    </>
  );
}

/** Shown once an app is connected. */
function ConnectedAppsCard() {
  const q = useConnectedApps(false);
  if (!q.data?.length) return loadError(q) ? <ErrorBox error={loadError(q)} /> : null;
  return (
    <TitledBox title="Connected apps" hint="Apps that can read your records" icon={Plug}>
      <div className="grid gap-3 text-sm">
        <ConnectedAppList apps={q.data} admin={false} />
      </div>
    </TitledBox>
  );
}

function useSetUser() {
  const qc = useQueryClient();
  return (u?: User) => {
    if (u) qc.setQueryData<Me | null>(["me"], (m) => (m ? { ...m, user: u } : m));
    else qc.invalidateQueries({ queryKey: ["me"] });
  };
}

function Saved({ show }: { show: boolean }) {
  return show ? <span role="status" className="text-sm text-success">Saved</span> : null;
}

// ---------- Profile ----------

function ChangeButton({ what, label = "Change", onClick }: { what: string; label?: string; onClick: () => void }) {
  return <Button variant="outline" size="sm" aria-label={`${label} ${what}`} onClick={onClick}>{label}</Button>;
}

function UsernameCard() {
  const user = useUser();
  const refreshMe = useSetUser();
  const [open, setOpen] = React.useState(false);
  const [ok, setOk] = React.useState(false);
  const [err, setErr] = React.useState<string | null>(null);
  const { register, handleSubmit, setError, formState, reset } = useForm({ defaultValues: { username: user.username, password: "" } });
  const submit = handleSubmit(async (v) => {
    setErr(null); setOk(false);
    try {
      await post("api/account/username", v);
      refreshMe(); setOk(true); setOpen(false);
    } catch (e) { const m = applyFieldErrors(e, setError); if (m) setErr(m); }
  });
  return (
    <TitledBox title="Username" hint="The name you sign in with" icon={UserRound} aside={<ChangeButton what="username" onClick={() => { reset({ username: user.username, password: "" }); setErr(null); setOk(false); setOpen(true); }} />}>
      <p className="break-words text-lg font-semibold">{user.username}</p>
      <Saved show={ok} />
      <Dialog open={open} onClose={() => setOpen(false)} title="Change username">
        <form onSubmit={submit} className="grid gap-3" noValidate>
          {err && <ErrorBox error={new Error(err)} />}
          <Field label="Username" htmlFor="u_name" error={formState.errors.username?.message}>
            <Input id="u_name" autoComplete="username" {...register("username")} />
          </Field>
          {user.has_password && (
            <Field label="Current password" htmlFor="u_pw" error={formState.errors.password?.message}>
              <Input id="u_pw" type="password" autoComplete="current-password" {...register("password")} />
            </Field>
          )}
          <Button type="submit" disabled={formState.isSubmitting}>Save username</Button>
        </form>
      </Dialog>
    </TitledBox>
  );
}

/** The server's view of the address-verification code (durations, so the browser clock doesn't matter). */
type Verification = {
  verification_sent: boolean;
  unchanged?: boolean;
  pending: boolean;
  expires_in_seconds: number;
  resend_after_seconds: number;
  send_error?: string;
};

/** Current time in ms, re-rendering every second while `active` (drives the countdowns). */
function useNow(active: boolean): [number, () => void] {
  const [now, setNow] = React.useState(() => Date.now());
  const refresh = React.useCallback(() => setNow(Date.now()), []);
  React.useEffect(() => {
    if (!active) return;
    refresh();
    const t = window.setInterval(refresh, 1000);
    return () => window.clearInterval(t);
  }, [active, refresh]);
  return [now, refresh];
}

function EmailCard() {
  const user = useUser();
  const me = useMe();
  const refreshMe = useSetUser();
  const [open, setOpen] = React.useState(false);
  const [msg, setMsg] = React.useState<string | null>(null);
  const [err, setErr] = React.useState<string | null>(null);
  const [code, setCode] = React.useState("");
  // Verification code state, next to the code box so feedback is seen where the user clicked.
  const [expiresAt, setExpiresAt] = React.useState<number | null>(null);
  const [resendAt, setResendAt] = React.useState(0);
  const [sending, setSending] = React.useState(false);
  const [verifying, setVerifying] = React.useState(false);
  const [status, setStatus] = React.useState<{ ok: boolean; text: string } | null>(null);
  const needsCode = !!user.email && !user.email_verified && !!me.data?.email_ready;
  const [now, refreshNow] = useNow(needsCode);

  const apply = React.useCallback((v: Pick<Verification, "pending" | "expires_in_seconds" | "resend_after_seconds">) => {
    const t = Date.now();
    setExpiresAt(v.pending ? t + v.expires_in_seconds * 1000 : null);
    setResendAt(v.resend_after_seconds > 0 ? t + v.resend_after_seconds * 1000 : 0);
    refreshNow();
  }, [refreshNow]);

  // Pick up a code sent earlier (e.g. before a page reload) and any cooldown.
  React.useEffect(() => {
    if (!needsCode) return;
    let live = true;
    get<Verification>("api/account/email/verification").then((v) => live && apply(v)).catch(() => {});
    return () => { live = false; };
  }, [needsCode, user.email, apply]);

  const form = useForm({ defaultValues: { email: user.email ?? "", password: "" } });
  const submit = form.handleSubmit(async (v) => {
    setErr(null); setMsg(null); setStatus(null);
    try {
      const r = await post<Verification>("api/account/email", v);
      refreshMe();
      setOpen(false);
      if (!v.email) { setMsg("Email removed."); return; }
      if (r.unchanged) { setMsg("That's already your address."); apply(r); return; }
      apply(r);
      if (r.verification_sent) { setCode(""); setStatus({ ok: true, text: `Saved. We sent a code to ${v.email}.` }); }
      else if (r.send_error) setStatus({ ok: false, text: `Saved, but no code was sent: ${r.send_error}.` });
      else setMsg("Saved. Email isn't configured on this server yet, so the address can't be verified until the administrator sets up SMTP.");
    } catch (e) { const m = applyFieldErrors(e, form.setError); if (m) setErr(m); }
  });
  const verify = async () => {
    setStatus(null); setVerifying(true);
    try { await post("api/account/email/verify", { code }); setCode(""); setExpiresAt(null); setMsg("Email verified."); refreshMe(); }
    catch (e) { setStatus({ ok: false, text: e instanceof ApiError ? (e.fields.code ?? e.message) : String(e) }); }
    finally { setVerifying(false); }
  };
  const resend = async () => {
    setStatus(null); setSending(true);
    try {
      const r = await post<Verification>("api/account/email/resend");
      apply(r); setCode("");
      setStatus({ ok: true, text: `New code sent to ${user.email}. Earlier codes no longer work.` });
    } catch (e) {
      if (e instanceof ApiError && typeof e.data.resend_after_seconds === "number") {
        apply(e.data as Pick<Verification, "pending" | "expires_in_seconds" | "resend_after_seconds">);
      }
      setStatus({ ok: false, text: e instanceof Error ? e.message : String(e) });
    } finally { setSending(false); }
  };

  const cooldown = Math.max(0, Math.ceil((resendAt - now) / 1000));
  const expired = expiresAt !== null && expiresAt <= now;
  return (
    <TitledBox title="Email" hint="For alerts and codes" icon={Mail}
      aside={<ChangeButton what="email" label={user.email ? "Change" : "Add"} onClick={() => { form.reset({ email: user.email ?? "", password: "" }); setErr(null); setOpen(true); }} />}>
      <div className="grid gap-3">
        <div className="flex flex-wrap items-center gap-x-2.5">
          <p className="min-w-0 break-words text-lg font-semibold">{user.email || "No address"}</p>
          {user.email && (user.email_verified ? <Badge variant="success">Verified</Badge> : <Badge variant="warning">Not verified</Badge>)}
        </div>
        {!user.email_verified && <p className="text-sm text-muted-foreground">Only verified addresses receive mail.</p>}
        {msg && <Notice>{msg}</Notice>}
        {needsCode && (
          <div className="grid gap-2 border-y py-3">
            <form className="flex flex-wrap items-end gap-2" onSubmit={(e) => { e.preventDefault(); if (code) void verify(); }}>
              <Field label="Verification code" htmlFor="e_code">
                <Input id="e_code" inputMode="numeric" autoComplete="one-time-code" value={code} onChange={(e) => setCode(e.target.value)} className="w-40" />
              </Field>
              <Button type="submit" disabled={!code || verifying}>{verifying && <Spinner className="size-4 text-current" />} Verify</Button>
              <Button type="button" variant="ghost" onClick={resend} disabled={sending || cooldown > 0} aria-describedby="e_code_status">
                {sending ? <><Spinner className="size-4 text-current" /> Sending…</> : cooldown > 0 ? `Resend code (${cooldown}s)` : "Resend code"}
              </Button>
            </form>
            <div id="e_code_status" role="status" aria-live="polite" className="grid gap-1 text-sm">
              {status && <p className={status.ok ? "text-success" : "font-medium text-destructive"}>{status.text}</p>}
              {expiresAt !== null && !expired && (
                <p className="text-muted-foreground">
                  The code expires at {clockTime(expiresAt)} (in {duration((expiresAt - now) / 1000)}).
                </p>
              )}
              {expired && <p className="text-muted-foreground">The code has expired. Request a new one.</p>}
              {expiresAt === null && !status && <p className="text-muted-foreground">Request a code to verify this address.</p>}
            </div>
          </div>
        )}
      </div>
      <Dialog open={open} onClose={() => setOpen(false)} title={user.email ? "Change email" : "Add email"}>
        <form onSubmit={submit} className="grid gap-3" noValidate>
          {err && <ErrorBox error={new Error(err)} />}
          <Field label="Email address" htmlFor="e_mail" error={form.formState.errors.email?.message} hint="Only verified addresses receive mail.">
            <Input id="e_mail" type="email" autoComplete="email" {...form.register("email")} />
          </Field>
          {user.has_password && (
            <Field label="Current password" htmlFor="e_pw" error={form.formState.errors.password?.message}>
              <Input id="e_pw" type="password" autoComplete="current-password" {...form.register("password")} />
            </Field>
          )}
          <Button type="submit" disabled={form.formState.isSubmitting}>Save email</Button>
        </form>
      </Dialog>
    </TitledBox>
  );
}

// Offered where someone secures their account: whoever else had it may have
// added a passkey. Ticked unless the user says otherwise.
function useRemovePasskeys() {
  const q = useQuery({ queryKey: ["passkeys"], queryFn: () => get<{ passkeys: unknown[] }>("api/account/passkeys") });
  const [remove, setRemove] = React.useState(true);
  const count = q.data?.passkeys.length ?? 0;
  return {
    body: count > 0 ? { remove_passkeys: remove } : {},
    reset: () => setRemove(true),
    checkbox: count > 0 && (
      <Checkbox label={`Also remove my passkeys (${count}), including any on this device`} checked={remove} onChange={(e) => setRemove(e.target.checked)} />
    ),
  };
}

function PasswordCard() {
  const user = useUser();
  const refreshMe = useSetUser();
  const [open, setOpen] = React.useState(false);
  const [ok, setOk] = React.useState(false);
  const [err, setErr] = React.useState<string | null>(null);
  const qc = useQueryClient();
  const passkeys = useRemovePasskeys();
  const { register, handleSubmit, setError, formState, reset } = useForm({ defaultValues: { current_password: "", new_password: "", confirm: "" } });
  const submit = handleSubmit(async (v) => {
    setErr(null); setOk(false);
    if (v.new_password !== v.confirm) { setError("confirm", { message: "passwords don't match" }); return; }
    try {
      await post("api/account/password", { current_password: v.current_password, new_password: v.new_password, ...passkeys.body });
      reset(); passkeys.reset(); setOk(true); setOpen(false); refreshMe();
      void qc.invalidateQueries({ queryKey: ["passkeys"] });
    } catch (e) { const m = applyFieldErrors(e, setError); if (m) setErr(m); }
  });
  const e = formState.errors;
  return (
    <TitledBox title="Password" hint="For signing in" icon={KeyRound}
      aside={<ChangeButton what="password" label={user.has_password ? "Change" : "Set"} onClick={() => { reset(); passkeys.reset(); setErr(null); setOk(false); setOpen(true); }} />}>
      <p className="text-lg font-semibold">{user.has_password ? <><span aria-hidden>••••••••••••</span><span className="sr-only">Set</span></> : "Not set"}</p>
      <Saved show={ok} />
      <Dialog open={open} onClose={() => setOpen(false)} title={user.has_password ? "Change password" : "Set a password"}>
        <form onSubmit={submit} className="grid gap-3" noValidate>
          {err && <ErrorBox error={new Error(err)} />}
          {user.has_password && (
            <Field label="Current password" htmlFor="p_cur" error={e.current_password?.message}>
              <Input id="p_cur" type="password" autoComplete="current-password" {...register("current_password")} />
            </Field>
          )}
          <div className="grid gap-3">
            <Field label="New password" htmlFor="p_new" error={e.new_password?.message} hint="At least 15 characters. A passphrase of a few words works well.">
              <Input id="p_new" type="password" autoComplete="new-password" {...register("new_password")} />
            </Field>
            <Field label="Confirm new password" htmlFor="p_conf" error={e.confirm?.message}>
              <Input id="p_conf" type="password" autoComplete="new-password" {...register("confirm")} />
            </Field>
          </div>
          {passkeys.checkbox}
          <Button type="submit" disabled={formState.isSubmitting}>Update password</Button>
          <p className="text-xs text-muted-foreground">Changing your password signs out your other sessions and forgets your other trusted devices.</p>
        </form>
      </Dialog>
    </TitledBox>
  );
}

// ---------- Security ----------

type MFAStatus = { method: User["mfa_method"]; recovery_codes_left: number; email_available: boolean; email_verified: boolean };

function RecoveryCodes({ codes, onClose }: { codes: string[]; onClose: () => void }) {
  const download = () => {
    const blob = new Blob([`${APP_NAME} recovery codes\n\n${codes.join("\n")}\n\nEach code works once.\n`], { type: "text/plain" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = "drivestead-recovery-codes.txt";
    a.click();
    URL.revokeObjectURL(a.href);
  };
  return (
    <div className="grid gap-3">
      <Notice>Save these recovery codes somewhere safe. Each one signs you in once if you lose your second factor. They won't be shown again.</Notice>
      <ul className="grid grid-cols-2 gap-2 rounded-md border bg-muted p-3 font-mono text-sm">
        {codes.map((c) => <li key={c}>{c}</li>)}
      </ul>
      <div className="flex gap-2">
        <Button variant="outline" onClick={download}><Download /> Download</Button>
        <Button onClick={onClose}>I've saved them</Button>
      </div>
    </div>
  );
}

function MFACard() {
  const user = useUser();
  const cfg = useAuthConfig();
  const ttl = cfg.data?.email_code_ttl_seconds;
  const refreshMe = useSetUser();
  const qc = useQueryClient();
  const status = useQuery({ queryKey: ["mfa"], queryFn: () => get<MFAStatus>("api/account/mfa") });
  const [dialog, setDialog] = React.useState<null | "totp" | "email" | "disable" | "codes">(null);
  const [codes, setCodes] = React.useState<string[] | null>(null);
  const done = (c?: string[]) => {
    qc.invalidateQueries({ queryKey: ["mfa"] });
    refreshMe();
    if (c) setCodes(c);
    setDialog(c ? "codes" : null);
  };
  if (status.isLoading) return <Loading />;
  if (loadError(status)) return <ErrorBox error={loadError(status)} />;
  const s = status.data!;
  const titles = { totp: "Set up authenticator app", email: "Email sign-in codes", disable: "Turn off two-factor", codes: "Recovery codes" };

  return (
    <TitledBox title="Two-factor authentication" hint="A second step after your password" icon={ShieldCheck}
      note={s.method === "none" ? <Badge variant="warning">Off</Badge> : <Badge variant="success">{s.method === "totp" ? "Authenticator app" : "Email sign-in codes"}</Badge>}>
<div className="grid gap-3 text-sm">
        <p className="text-muted-foreground">After your password, you'll also need a 6-digit code to sign in. Choose where it comes from:</p>
        <ul className="grid gap-1 pl-5 text-muted-foreground [list-style:disc]">
          <li><strong className="text-foreground">Authenticator app</strong> (TOTP), such as 1Password, Aegis or Google Authenticator. The stronger option.</li>
          <li><strong className="text-foreground">Email</strong>: we email you a new code each time you sign in. No app needed, but it's only as secure as your mailbox.</li>
        </ul>
        {s.method !== "none" && <p>Unused recovery codes: <strong>{s.recovery_codes_left}</strong></p>}
        <div className="flex flex-wrap gap-2">
          <Button className="h-auto min-h-10 whitespace-normal" onClick={() => setDialog("totp")}><KeyRound /> {s.method === "totp" ? "Set up authenticator again" : "Set up authenticator app"}</Button>
          {s.method !== "email" && (
            <Button variant="outline" className="h-auto min-h-10 whitespace-normal" onClick={() => setDialog("email")} disabled={!s.email_available || !s.email_verified}
              title={!s.email_available ? "The administrator hasn't configured email" : !s.email_verified ? "Verify your email first" : undefined}>
              Email me a code at each sign-in
            </Button>
          )}
          {s.method !== "none" && <Button variant="outline" className="h-auto min-h-10 whitespace-normal" onClick={() => setDialog("codes")}>Get new recovery codes</Button>}
          {s.method !== "none" && <Button variant="ghost" onClick={() => setDialog("disable")}>Turn off two-factor</Button>}
        </div>
        {(!s.email_available || !s.email_verified) && s.method !== "email" && (
          <p className="text-xs text-muted-foreground">
            Email sign-in codes need {!s.email_available ? "the administrator to configure SMTP" : "a verified email address (Profile tab)"}.
          </p>
        )}
      </div>
      <Dialog open={dialog !== null} onClose={() => { setDialog(null); setCodes(null); }} title={dialog ? titles[dialog] : ""}>
        {dialog === "totp" && <TOTPEnroll needsPassword={user.has_password} onDone={done} />}
        {dialog === "email" && (
          <div className="grid gap-3">
            <p className="text-sm">
              Each time you sign in, after your password, we'll email a 6-digit code to <strong>{user.email}</strong>.
              Enter it to finish signing in. Each code works once{ttl ? ` and expires after ${duration(ttl)}` : ""}.
            </p>
            <p className="text-sm text-muted-foreground">Anyone who can read that mailbox could use the codes, so an authenticator app is safer. You'll also get recovery codes in case email isn't available.</p>
            <PasswordPrompt label="Turn on email sign-in codes" needsPassword={user.has_password}
              onSubmit={async (pw) => done((await post<{ recovery_codes: string[] }>("api/account/mfa/email/enable", { password: pw })).recovery_codes)} />
          </div>
        )}
        {dialog === "disable" && (
          <PasswordPrompt label="Turn off two-factor" danger needsPassword={user.has_password}
            onSubmit={async (pw) => { await post("api/account/mfa/disable", { password: pw }); done(); }} />
        )}
        {dialog === "codes" && (codes ? <RecoveryCodes codes={codes} onClose={() => { setCodes(null); setDialog(null); }} /> : (
          <PasswordPrompt label="Generate new codes (old ones stop working)" needsPassword={user.has_password}
            onSubmit={async (pw) => setCodes((await post<{ recovery_codes: string[] }>("api/account/mfa/recovery-codes", { password: pw })).recovery_codes)} />
        ))}
      </Dialog>
    </TitledBox>
  );
}

function TOTPEnroll({ needsPassword, onDone }: { needsPassword: boolean; onDone: (codes: string[]) => void }) {
  const [enrol, setEnrol] = React.useState<{ enrollment: string; secret: string; uri: string; qr: string } | null>(null);
  const [code, setCode] = React.useState("");
  const [err, setErr] = React.useState<string | null>(null);
  if (!enrol) {
    return (
      <PasswordPrompt label="Continue" needsPassword={needsPassword} onSubmit={async (pw) => {
        const r = await post<{ enrollment: string; secret: string; uri: string }>("api/account/mfa/totp/begin", { password: pw });
        const qr = await QRCode.toDataURL(r.uri, { margin: 1, width: 220, errorCorrectionLevel: "M" });
        setEnrol({ ...r, qr });
      }} />
    );
  }
  const confirm = async (e: React.FormEvent) => {
    e.preventDefault(); setErr(null);
    try {
      const r = await post<{ recovery_codes: string[] }>("api/account/mfa/totp/confirm", { enrollment: enrol.enrollment, code });
      onDone(r.recovery_codes);
    } catch (x) { setErr(x instanceof ApiError ? (x.fields.code ?? x.message) : String(x)); }
  };
  return (
    <form onSubmit={confirm} className="grid gap-3">
      <p className="text-sm">Scan this with your authenticator app, then enter the 6-digit code it shows.</p>
      <img src={enrol.qr} alt="QR code for your authenticator app" className="mx-auto size-56 rounded bg-white p-2" />
      <details className="text-sm">
        <summary className="text-muted-foreground">Can't scan? Enter the key manually</summary>
        <code className="mt-2 block break-all rounded bg-muted p-2 font-mono">{enrol.secret}</code>
      </details>
      {err && <ErrorBox error={new Error(err)} />}
      <Field label="Code from the app" htmlFor="totp_code">
        <Input id="totp_code" inputMode="numeric" autoComplete="one-time-code" maxLength={6} value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))} autoFocus />
      </Field>
      <Button type="submit" disabled={code.length !== 6}>Turn on</Button>
    </form>
  );
}

type Identity = { id: number; provider: "oidc" | "saml"; subject: string; created_at: number };

function IdentitiesCard() {
  const cfg = useAuthConfig();
  const qc = useQueryClient();
  const confirm = useConfirm();
  const ids = useQuery({ queryKey: ["identities"], queryFn: () => get<Identity[]>("api/account/identities") });
  const [err, setErr] = React.useState<unknown>(null);
  const user = useUser();
  const [password, setPassword] = React.useState("");
  if (!cfg.data?.oidc && !cfg.data?.saml) return null;
  const unlink = async (i: Identity) => {
    if (!confirm("Unlink this sign-in method?")) return;
    setErr(null);
    try { await del(`api/account/identities/${i.id}`, { password }); setPassword(""); qc.invalidateQueries({ queryKey: ["identities"] }); } catch (e) { fail(e); }
  };
  // The server checks the password first, then the browser goes to the provider.
  const link = async (provider: "oidc" | "saml") => {
    setErr(null);
    try {
      await post("api/account/identities/link", { password });
      window.location.assign(apiUrl(`api/auth/${provider}/login?link=1`));
    } catch (e) { fail(e); }
  };
  const fail = (e: unknown) => setErr(e instanceof ApiError && e.fields?.password ? new Error(e.fields.password) : e);
  const linked = (p: string) => ids.data?.some((i) => i.provider === p);
  return (
    <TitledBox title="Single sign-on" hint="Sign in with an account you have elsewhere" icon={LogIn}>
      <div className="grid gap-3 text-sm">
        <ErrorBox error={err} />
        {ids.data?.length ? (
          <ul className="-my-1 divide-y">
            {ids.data.map((i) => (
              <li key={i.id} className="flex items-center justify-between gap-2 py-2">
                <span><Badge variant="outline" className="mr-2 uppercase">{i.provider}</Badge><span className="font-mono text-xs">{i.subject}</span></span>
                <Button variant="ghost" size="icon" aria-label="Unlink" onClick={() => unlink(i)}><X /></Button>
              </li>
            ))}
          </ul>
        ) : <p className="text-muted-foreground">No linked identity providers.</p>}
        {user.has_password && (
          <Field label="Your password, to link or unlink" htmlFor="sso_pw">
            <Input id="sso_pw" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
        )}
        <div className="flex flex-wrap gap-2">
          {cfg.data.oidc && !linked("oidc") && <Button variant="outline" onClick={() => link("oidc")}>Link {cfg.data.oidc.name}</Button>}
          {cfg.data.saml && !linked("saml") && <Button variant="outline" onClick={() => link("saml")}>Link {cfg.data.saml.name}</Button>}
        </div>
      </div>
    </TitledBox>
  );
}

type TrustedDevice = {
  id: number;
  name: string;
  current: boolean;
  created_at: number;
  last_used_at: number;
  expires_at: number;
  last_ip: string | null;
  user_agent: string | null;
};

function TrustedDevicesCard() {
  const qc = useQueryClient();
  const confirm = useConfirm();
  const user = useUser();
  const devices = useQuery({
    queryKey: ["devices"],
    queryFn: () => get<{ enabled: boolean; idle_days: number; max_days: number; devices: TrustedDevice[] }>("api/account/devices"),
  });
  const [err, setErr] = React.useState<unknown>(null);
  const [editing, setEditing] = React.useState<number | null>(null);
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ["devices"] });
    qc.invalidateQueries({ queryKey: ["sessions"] });
  };
  // Signing out other devices needs the password; forgetting this one doesn't.
  const [asking, setAsking] = React.useState<TrustedDevice | "all" | null>(null);
  const forget = async (password: string) => {
    if (asking === "all") await post("api/account/devices/revoke-all", { password });
    else if (asking) await del(`api/account/devices/${asking.id}`, { password });
    setAsking(null); setErr(null); refresh();
  };
  const revoke = async (d: TrustedDevice) => {
    if (!d.current) { setAsking(d); return; }
    if (!confirm("Forget this device? You stay signed in for now, but will need to sign in again when this session ends.")) return;
    setErr(null);
    try {
      await del(`api/account/devices/${d.id}`);
      refresh();
    } catch (e) {
      setErr(e);
    }
  };
  const list = devices.data?.devices ?? [];
  if (devices.data && !devices.data.enabled && list.length === 0) return null;
  return (
    <TitledBox title="Trusted devices" hint="Devices that stay signed in" icon={Smartphone}
      aside={list.length > 0 && <Button variant="outline" size="sm" onClick={() => setAsking("all")}><Trash2 /> Forget all</Button>}>
<div className="grid gap-3 text-sm">
        <p className="text-muted-foreground">
          Devices where you chose "Keep me signed in" sign back in on their own when a session ends. Each is forgotten
          after {devices.data?.idle_days ?? 90} days without use, or {devices.data?.max_days ?? 365} days after it was
          added. Changing your password or two-factor settings forgets all other devices.
        </p>
        {err != null && <ErrorBox error={err} />}
        {devices.isLoading ? <Loading /> : list.length === 0 ? (
          <p className="text-muted-foreground">No trusted devices.</p>
        ) : (
          <ul className="divide-y">
            {list.map((d) => (
              <li key={d.id} className="flex items-start gap-3 py-2">
                <Smartphone className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden />
                <div className="min-w-0 flex-1">
                  {editing === d.id ? (
                    <RenameDevice device={d} onDone={() => { setEditing(null); refresh(); }} />
                  ) : (
                    <div className="flex items-center gap-2">
                      <span className="truncate font-medium">{d.name}</span>
                      {d.current && <Badge className="shrink-0 whitespace-nowrap">This device</Badge>}
                    </div>
                  )}
                  <div className="text-xs text-muted-foreground">
                    Last used {dateTime(d.last_used_at)} from {d.last_ip ?? "unknown IP"}, added {date(d.created_at)},
                    expires {date(d.expires_at)}
                  </div>
                </div>
                {editing !== d.id && (
                  <div className="flex shrink-0 gap-1">
                    <Button variant="ghost" size="icon" aria-label={`Rename ${d.name}`} onClick={() => setEditing(d.id)}><Pencil /></Button>
                    <Button variant="ghost" size="icon" aria-label={`Forget ${d.name}`} onClick={() => revoke(d)}><Trash2 /></Button>
                  </div>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>
      <Dialog open={asking !== null} onClose={() => setAsking(null)} title={asking === "all" ? "Forget all trusted devices" : "Forget this trusted device"}>
        <div className="grid gap-3">
          <p className="text-sm">
            {asking === "all" ? "Every trusted device is forgotten, including this one. Other devices are signed out immediately."
              : <><strong>{asking?.name}</strong> is forgotten and signed out immediately.</>}
          </p>
          <PasswordPrompt label="Forget" danger needsPassword={user.has_password} onSubmit={forget} />
        </div>
      </Dialog>
    </TitledBox>
  );
}

function RenameDevice({ device, onDone }: { device: TrustedDevice; onDone: () => void }) {
  const { register, handleSubmit, setError, formState } = useForm<{ name: string }>({ defaultValues: { name: device.name } });
  const [err, setErr] = React.useState<string | null>(null);
  const submit = handleSubmit(async ({ name }) => {
    setErr(null);
    try {
      await patch(`api/account/devices/${device.id}`, { name });
      onDone();
    } catch (e) {
      const m = applyFieldErrors(e, setError);
      if (m) setErr(m);
    }
  });
  return (
    <form onSubmit={submit} className="grid gap-1" noValidate>
      <div className="flex gap-1">
        <Input aria-label="Device name" maxLength={80} autoFocus {...register("name", { required: true })} />
        <Button type="submit" size="icon" aria-label="Save name" disabled={formState.isSubmitting}><Check /></Button>
        <Button type="button" variant="ghost" size="icon" aria-label="Cancel" onClick={onDone}><X /></Button>
      </div>
      {(formState.errors.name?.message || err) && <p className="text-xs text-destructive">{formState.errors.name?.message ?? err}</p>}
    </form>
  );
}

type Session = { current: boolean; auth_method: string; created_at: number; last_seen_at: number; ip: string | null; user_agent: string | null };

function SessionsCard() {
  const qc = useQueryClient();
  const sessions = useQuery({ queryKey: ["sessions"], queryFn: () => get<Session[]>("api/account/sessions") });
  const [msg, setMsg] = React.useState<string | null>(null);
  const passkeys = useRemovePasskeys();
  const user = useUser();
  const [asking, setAsking] = React.useState(false);
  const revoke = async (password: string) => {
    const r = await post<{ revoked: number; devices_revoked: number; passkeys_removed: number }>(
      "api/account/sessions/revoke-others", { password, ...passkeys.body });
    setAsking(false);
    const devices = r.devices_revoked ? ` and forgot ${r.devices_revoked} trusted device${r.devices_revoked === 1 ? "" : "s"}` : "";
    const removed = r.passkeys_removed ? ` Removed ${r.passkeys_removed} passkey${r.passkeys_removed === 1 ? "" : "s"}.` : "";
    setMsg(`Signed out ${r.revoked} other session${r.revoked === 1 ? "" : "s"}${devices}.${removed}`);
    passkeys.reset();
    qc.invalidateQueries({ queryKey: ["passkeys"] });
    qc.invalidateQueries({ queryKey: ["sessions"] });
    qc.invalidateQueries({ queryKey: ["devices"] });
  };
  return (
    <TitledBox title="Active sessions" hint="Where you are signed in now" icon={MonitorSmartphone}
      aside={<Button variant="outline" size="sm" className="h-auto min-h-9 whitespace-normal" onClick={() => { setMsg(null); setAsking(true); }}><LogOut /> Sign out others</Button>}>
<div className="text-sm">
        {msg && <Notice className="mb-3">{msg}</Notice>}
        {sessions.isLoading ? <Loading /> : (
          <ul className="divide-y">
            {sessions.data?.map((s, i) => (
              <li key={i} className="py-2">
                <div className="flex items-center gap-2">
                  <span className="truncate">{s.user_agent ?? "Unknown device"}</span>
                  {s.current && <Badge className="shrink-0 whitespace-nowrap">This device</Badge>}
                </div>
                <div className="text-xs text-muted-foreground">
                  {s.ip ?? "unknown IP"}, via {s.auth_method}, signed in {dateTime(s.created_at)}, last active {dateTime(s.last_seen_at)}
                </div>
              </li>
            ))}
          </ul>
        )}
      </div>
      <Dialog open={asking} onClose={() => { setAsking(false); passkeys.reset(); }} title="Sign out other devices">
        <div className="grid gap-3">
          <p className="text-sm">Every other device is signed out, and other trusted devices are forgotten.</p>
          {passkeys.checkbox}
          <PasswordPrompt label="Sign out other devices" danger needsPassword={user.has_password} onSubmit={revoke} />
        </div>
      </Dialog>
    </TitledBox>
  );
}

// ---------- Preferences ----------

const COMMON_TZ = ["America/New_York", "America/Chicago", "America/Denver", "America/Phoenix", "America/Los_Angeles",
  "America/Anchorage", "Pacific/Honolulu", "America/Toronto", "Europe/London", "Europe/Berlin", "Australia/Sydney", "UTC"];

const HOME_VEHICLES: Record<User["home_vehicles"], { name: string; hint: string }> = {
  road: { name: "Road", hint: "A car drives toward the next service set by mileage." },
  bars: { name: "Fuel economy bars", hint: "The last ten full tanks as small bars, with the average as a dashed line. They appear after two." },
  photos: { name: "Photos", hint: "Each vehicle's cover photo beside its figures." },
  table: { name: "Table", hint: "Only the figures, one line per vehicle." },
};

const ACCENTS = [["ink", "Ink"], ["blue", "Blue"], ["teal", "Teal"], ["indigo", "Indigo"], ["purple", "Purple"], ["magenta", "Magenta"]] as const;

function AccentBox({ value, onChange, error, note }: { value: Accent; onChange: (a: Accent) => void; error?: string; note?: React.ReactNode }) {
  return (
    <TitledBox title="Highlight color" note={note} hint="For buttons, the open tab, links and icons" icon={Palette} className="lg:col-span-full">
      <fieldset className="grid grid-cols-3 gap-2 sm:grid-cols-6 lg:max-w-3xl">
        <legend className="sr-only">Highlight color</legend>
        {ACCENTS.map(([key, name]) => (
          <label key={key} className="grid cursor-pointer justify-items-center gap-1.5 rounded-md border border-input/60 px-2 py-2.5 text-sm hover:bg-muted has-checked:border-primary has-checked:font-medium has-checked:ring-1 has-checked:ring-primary has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-ring">
            <input type="radio" name="accent" value={key} className="sr-only" checked={value === key} onChange={() => onChange(key)} />
            <span data-accent={key} className="grid size-9 place-items-center rounded-full bg-primary text-primary-foreground">{value === key && <Check className="size-5" aria-hidden />}</span>
            {name}
          </label>
        ))}
      </fieldset>
      {error && <p className="mt-2 text-sm text-destructive">{error}</p>}
    </TitledBox>
  );
}

type PrefsValues = Record<"distance_unit" | "volume_unit" | "economy_unit" | "currency" | "timezone" | "fuel_tracking", string> & {
  reminder_lead_distance: string; reminder_lead_days: string; reminder_overdue_distance: string; reminder_overdue_days: string;
  notify_email: boolean; hide_archived: boolean; home_vehicles: User["home_vehicles"]; accent: Accent;
};
type PrefsBox = "units" | "color" | "home" | "archived" | "reminders";

const prefsOf = (u: User): PrefsValues => ({
  distance_unit: u.distance_unit, volume_unit: u.volume_unit, economy_unit: u.economy_unit,
  currency: u.currency, timezone: u.timezone, fuel_tracking: u.fuel_tracking,
  reminder_lead_distance: String(u.reminder_lead_distance), reminder_lead_days: String(u.reminder_lead_days),
  reminder_overdue_distance: String(u.reminder_overdue_distance), reminder_overdue_days: String(u.reminder_overdue_days),
  notify_email: u.notify_email, hide_archived: u.hide_archived, home_vehicles: u.home_vehicles, accent: u.accent,
});

/** Each choice is saved as it is made; a typed one when you leave its box or press Enter. */
function PreferencesCard() {
  const user = useUser();
  const setUser = useSetUser();
  const qc = useQueryClient();
  const saved = React.useRef(user);
  const queue = React.useRef(Promise.resolve());
  const [status, setStatus] = React.useState<{ box: PrefsBox; state: "saved"; keys: (keyof PrefsValues)[] } | { box: PrefsBox; state: "failed"; message: string } | null>(null);
  const [spoken, setSpoken] = React.useState("");
  const { register, setError, clearErrors, formState, setValue, getValues, watch } = useForm<PrefsValues>({ defaultValues: prefsOf(user) });
  // The chosen color shows at once; one that could not be saved goes back.
  const accent = watch("accent");
  React.useEffect(() => {
    showAccent(accent);
    return () => showAccent(user.accent);
  }, [accent, user.accent]);

  // One at a time, each on top of what the server last accepted, so quick
  // changes can't overwrite one another.
  const save = (box: PrefsBox, what: string, patch: Partial<PrefsValues>) => {
    queue.current = queue.current.then(async () => {
      const keys = Object.keys(patch) as (keyof PrefsValues)[];
      const next = { ...prefsOf(saved.current), ...patch };
      const windows = reminderWindows(next);
      setStatus(null);
      setSpoken("");
      clearErrors(keys);
      const bad = keys.filter((k) => k in windows.errors);
      if (bad.length) {
        for (const k of bad) setError(k, { message: (windows.errors as Record<string, string>)[k] });
        setStatus({ box, state: "failed", message: `${what} was not saved. Check the marked field.` });
        return;
      }
      try {
        const u = await put<User>("api/account/preferences", { ...next, ...windows.body });
        saved.current = u;
        setUser(u);
        dataKeys.forEach((k) => qc.invalidateQueries({ queryKey: [k] }));
        setStatus({ box, state: "saved", keys });
        setSpoken(`${what} saved.`);
      } catch (x) {
        const message = applyFieldErrors(x, setError);
        // A picked choice goes back to what is saved; typed text stays, to be corrected.
        for (const k of keys) {
          if (k !== "currency" && k !== "timezone" && !k.startsWith("reminder_")) setValue(k, prefsOf(saved.current)[k]);
        }
        setStatus({ box, state: "failed", message: `${what} was not saved. ${message ?? "Check the marked field."}` });
      }
    });
  };
  /** A typed field: saved when you leave it or press Enter, if it changed. */
  const typed = (box: PrefsBox, what: string, k: "currency" | "timezone" | "reminder_lead_distance" | "reminder_lead_days" | "reminder_overdue_distance" | "reminder_overdue_days") => {
    const commit = () => {
      let value = getValues(k).trim();
      if (k === "currency") value = value.toUpperCase();
      if (value !== prefsOf(saved.current)[k]) return save(box, what, { [k]: value });
      // Back to what is saved: nothing to send, and nothing left to complain about.
      clearErrors(k);
      setStatus((now) => (now?.box === box && now.state === "failed" ? null : now));
    };
    return {
      ...register(k, { onBlur: commit }),
      onKeyDown: (ev: React.KeyboardEvent) => { if (ev.key === "Enter") { ev.preventDefault(); commit(); } },
    };
  };
  /** A list or checkbox: saved as it changes. */
  const picked = (box: PrefsBox, what: string, k: keyof PrefsValues) =>
    register(k, { onChange: () => save(box, what, { [k]: getValues(k) }) });
  // Fields with a line of their own say it there; the box's heading says it for the rest.
  const ownLine: (keyof PrefsValues)[] = ["currency", "distance_unit", "economy_unit", "fuel_tracking", "home_vehicles", "reminder_lead_days", "reminder_lead_distance", "reminder_overdue_days", "reminder_overdue_distance", "timezone", "volume_unit"];
  const note = (box: PrefsBox) => status?.box === box && status.state === "saved" && !status.keys.every((k) => ownLine.includes(k)) &&
    <span aria-hidden className="flex items-center gap-1 text-sm font-medium text-success"><Check className="size-4" />Saved</span>;
  /** Under the field just changed, where it is in view; otherwise its usual hint. */
  const hint = (k: keyof PrefsValues, text?: string) => (status?.state === "saved" && status.keys.includes(k)
    ? <span aria-hidden className="flex items-center gap-1 font-medium text-success"><Check className="size-3.5" />Saved</span>
    : text);
  const failed = (box: PrefsBox) => status?.box === box && status.state === "failed" &&
    <div className="mb-3"><ErrorBox error={new Error(status.message)} /></div>;
  const units = (v: Pick<PrefsValues, "distance_unit" | "volume_unit" | "economy_unit">) => {
    for (const k of ["distance_unit", "volume_unit", "economy_unit"] as const) setValue(k, v[k]);
    save("units", "Units", v);
  };
  const metric = () => units({ distance_unit: "km", volume_unit: "l", economy_unit: "l_100km" });
  const us = () => units({ distance_unit: "mi", volume_unit: "gal_us", economy_unit: "mpg_us" });
  const e = formState.errors;
  const dist = watch("distance_unit") === "km" ? "km" : "mi";

  return (
    <form onSubmit={(ev) => ev.preventDefault()} className="grid grid-cols-[minmax(0,1fr)] gap-4 lg:col-span-full lg:grid-cols-2" noValidate>
      {/* Always there, so a screen reader hears each save. */}
      <p role="status" className="sr-only">{spoken}</p>
      <p className="text-sm text-muted-foreground lg:col-span-full">Changes on this page are saved as you make them.</p>
      <TitledBox title="Units and region" note={note("units")} hint="How distances, money and dates are shown" icon={Ruler} className="lg:col-span-full"
        aside={<div className="flex flex-wrap gap-1.5"><Button size="sm" variant="outline" onClick={us}>Use US units</Button><Button size="sm" variant="outline" onClick={metric}>Use metric units</Button></div>}>
        {failed("units")}
        <div className="grid gap-3 sm:grid-cols-3">
          <Field label="Distance" htmlFor="distance_unit" error={e.distance_unit?.message} hint={hint("distance_unit")}>
            <Select id="distance_unit" {...picked("units", "Distance", "distance_unit")}><option value="mi">Miles</option><option value="km">Kilometers</option></Select>
          </Field>
          <Field label="Volume" htmlFor="volume_unit" error={e.volume_unit?.message} hint={hint("volume_unit")}>
            <Select id="volume_unit" {...picked("units", "Volume", "volume_unit")}><option value="gal_us">US gallons</option><option value="l">Liters</option></Select>
          </Field>
          <Field label="Fuel economy" htmlFor="economy_unit" error={e.economy_unit?.message} hint={hint("economy_unit")}>
            <Select id="economy_unit" {...picked("units", "Fuel economy", "economy_unit")}>
              <option value="mpg_us">MPG (US)</option><option value="l_100km">L/100 km</option><option value="km_l">km/L</option>
            </Select>
          </Field>
          <Field label="Currency" htmlFor="currency" error={e.currency?.message} hint={hint("currency", "3-letter code, e.g. USD")}>
            <Input id="currency" maxLength={3} className="uppercase" {...typed("units", "Currency", "currency")} />
          </Field>
          <Field label="Time zone" htmlFor="timezone" error={e.timezone?.message} hint={hint("timezone", "Used for due dates and reminder emails")}>
            <Input id="timezone" list="tz-list" {...typed("units", "Time zone", "timezone")} />
            <datalist id="tz-list">{COMMON_TZ.map((z) => <option key={z} value={z} />)}</datalist>
          </Field>
          <Field label="Fuel tracking" htmlFor="fuel_tracking" error={e.fuel_tracking?.message} hint={hint("fuel_tracking")}>
            <Select id="fuel_tracking" {...picked("units", "Fuel tracking", "fuel_tracking")}>
              <option value="odometer">Odometer reading (recommended)</option>
              <option value="trip">Trip distance per fill-up</option>
            </Select>
          </Field>
        </div>
      </TitledBox>
      {failed("color") && <div className="lg:col-span-full">{failed("color")}</div>}
      <AccentBox value={accent} note={note("color")} onChange={(a) => { setValue("accent", a); save("color", "Highlight color", { accent: a }); }} error={e.accent?.message} />
      <TitledBox title="Vehicles on Home" note={note("home")} hint="How they look at the top of the page" icon={Car}>
        <div>
          {failed("home")}
          <Field label="Style" htmlFor="home_vehicles" error={e.home_vehicles?.message} hint={hint("home_vehicles", HOME_VEHICLES[watch("home_vehicles")].hint)}>
            <Select id="home_vehicles" className="sm:max-w-xs" {...picked("home", "Vehicle style", "home_vehicles")}>
              {Object.entries(HOME_VEHICLES).map(([style, { name }]) => <option key={style} value={style}>{name}</option>)}
            </Select>
          </Field>
        </div>
      </TitledBox>
      <TitledBox title="Archived vehicles" note={note("archived")} hint="Keep the ones you no longer drive out of the way" icon={Archive}>
        <div className="grid gap-1">
          {failed("archived")}
          <Checkbox className="min-h-11" label="Hide archived vehicles" aria-describedby="hide_archived_hint" {...picked("archived", "Hide archived vehicles", "hide_archived")} />
          <p id="hide_archived_hint" className="text-sm text-muted-foreground">
            The Vehicles page keeps them under a closed line at the end. Home and Service leave out what belongs to them. What they cost stays in the totals.
          </p>
        </div>
      </TitledBox>
      <TitledBox title="Service reminders" note={note("reminders")} hint="When a service counts as approaching or past due" icon={CalendarClock} className="lg:col-span-full">
        <div className="grid gap-3">
          {failed("reminders")}
          <p className="text-sm text-muted-foreground">
            A scheduled service shows as <strong>approaching</strong> within the lead window, <strong>due</strong> once reached,
            and <strong>past due</strong> after the grace window.
          </p>
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <Field label={`Approaching: within (${dist})`} htmlFor="rld" error={e.reminder_lead_distance?.message} hint={hint("reminder_lead_distance")}>
              <Input id="rld" inputMode="numeric" {...typed("reminders", "Approaching distance", "reminder_lead_distance")} />
            </Field>
            <Field label="Approaching: within (days)" htmlFor="rlday" error={e.reminder_lead_days?.message} hint={hint("reminder_lead_days")}>
              <Input id="rlday" inputMode="numeric" {...typed("reminders", "Approaching days", "reminder_lead_days")} />
            </Field>
            <Field label={`Past due: more than (${dist}) over`} htmlFor="rod" error={e.reminder_overdue_distance?.message} hint={hint("reminder_overdue_distance")}>
              <Input id="rod" inputMode="numeric" {...typed("reminders", "Past due distance", "reminder_overdue_distance")} />
            </Field>
            <Field label="Past due: more than (days) late" htmlFor="roday" error={e.reminder_overdue_days?.message} hint={hint("reminder_overdue_days")}>
              <Input id="roday" inputMode="numeric" {...typed("reminders", "Past due days", "reminder_overdue_days")} />
            </Field>
          </div>
          <p className="text-sm text-muted-foreground">Choose email and push for each kind of alert under Notifications below.</p>
        </div>
      </TitledBox>
    </form>
  );
}

// ---------- Data ----------

function ExportCard() {
  const kinds = [
    ["vehicles", "Vehicles"], ["fuel", "Fill-ups"], ["service", "Service records"], ["upgrades", "Upgrades"], ["expenses", "Other expenses"], ["reminders", "Scheduled services"], ["warranties", "Warranties"], ["tires", "Tires and wheels"], ["tread", "Tire tread"], ["issues", "Issues"],
  ] as const;
  const user = useUser();
  return (
    <TitledBox title="Export" hint="Download your records as CSV for spreadsheets" icon={Download} className="lg:col-span-full">
      <div className="grid gap-3 text-sm">
        {user.role === "admin" && <p className="text-muted-foreground">Full backups (all users, photos and settings) are under Admin → Backup.</p>}
        <div className="flex flex-wrap gap-2">
          {kinds.map(([k, label]) => (
            <Button key={k} variant="outline" className="h-auto min-h-10 whitespace-normal" asChild><a href={apiUrl(`api/export/${k}`)} download><Download /> {label}</a></Button>
          ))}
        </div>
      </div>
    </TitledBox>
  );
}

/** A long list that stays closed until wanted. */
function Folded({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <details>
      <summary className="flex min-h-11 w-fit items-center text-sm font-medium underline underline-offset-4">{label}</summary>
      <div className="mt-2 grid gap-3 text-sm">{children}</div>
    </details>
  );
}

function ServiceTypesCard() {
  const types = useServiceTypes();
  const qc = useQueryClient();
  const [name, setName] = React.useState("");
  const [edit, setEdit] = React.useState<{ id: number; name: string; archived: boolean } | null>(null);
  const [err, setErr] = React.useState<unknown>(null);
  const refresh = () => qc.invalidateQueries({ queryKey: ["service-types"] });
  const add = async (e: React.FormEvent) => {
    e.preventDefault(); setErr(null);
    try { await post("api/service-types", { name }); setName(""); refresh(); } catch (x) { setErr(x); }
  };
  const confirm = useConfirm();
  const remove = async (t: { id: number; name: string }) => {
    if (!confirm(`Delete the service type "${t.name}"?`)) return;
    setErr(null);
    try { await del(`api/service-types/${t.id}`); refresh(); } catch (x) { setErr(x); }
  };
  const save = async (t: { id: number; name: string; archived: boolean }) => {
    setErr(null);
    try { await put(`api/service-types/${t.id}`, { name: t.name, archived: t.archived }); setEdit(null); refresh(); } catch (x) { setErr(x); }
  };
  return (
    <TitledBox title="Service types" hint="The list to choose from when you log a service" icon={Wrench}>
      <Folded label={`Show and change service types${types.data ? ` (${types.data.length})` : ""}`}>
        <ErrorBox error={err} />
        <form onSubmit={add} className="flex gap-2">
          <Input placeholder="New type, e.g. Coolant flush" value={name} onChange={(e) => setName(e.target.value)} aria-label="New service type" />
          <Button type="submit" disabled={!name.trim()}>Add</Button>
        </form>
        <ul className="-my-1 divide-y">
          {types.data?.map((t) => (
            <li key={t.id} className="flex flex-wrap items-center justify-between gap-2 py-2">
              <span className={t.archived ? "text-muted-foreground line-through" : ""}>{t.name}</span>
              <span className="flex gap-1">
                <Button variant="ghost" size="icon" aria-label={`Rename ${t.name}`} onClick={() => setEdit({ ...t })}><Pencil /></Button>
                <Button variant="ghost" size="sm" onClick={() => save({ ...t, archived: !t.archived })}>{t.archived ? "Unhide" : "Hide"}</Button>
                <Button variant="ghost" size="icon" aria-label={`Delete ${t.name}`} onClick={() => remove(t)}><Trash2 /></Button>
              </span>
            </li>
          ))}
        </ul>
        <p className="text-xs text-muted-foreground">Hidden types stay on past records but aren't offered for new ones. Only types that nothing uses can be deleted.</p>
      </Folded>
      <Dialog open={!!edit} onClose={() => setEdit(null)} title="Rename service type">
        {edit && (
          <form className="grid gap-3" onSubmit={(e) => { e.preventDefault(); save(edit); }}>
            <Input value={edit.name} onChange={(e) => setEdit({ ...edit, name: e.target.value })} aria-label="Name" autoFocus />
            <Button type="submit">Save</Button>
          </form>
        )}
      </Dialog>
    </TitledBox>
  );
}

function ExpenseCategoriesCard() {
  const cats = useExpenseCategories();
  const qc = useQueryClient();
  const [name, setName] = React.useState("");
  const [edit, setEdit] = React.useState<{ id: number; name: string; shared: boolean; archived: boolean } | null>(null);
  const [err, setErr] = React.useState<unknown>(null);
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ["expense-categories"] });
    qc.invalidateQueries({ queryKey: ["expenses"] });
  };
  const add = async (e: React.FormEvent) => {
    e.preventDefault(); setErr(null);
    try { await post("api/expense-categories", { name, shared: false }); setName(""); refresh(); } catch (x) { setErr(x); }
  };
  const save = async (c: { id: number; name: string; shared: boolean; archived: boolean }) => {
    setErr(null);
    try { await put(`api/expense-categories/${c.id}`, c); setEdit(null); refresh(); } catch (x) { setErr(x); }
  };
  return (
    <TitledBox title="Expense categories" hint="The list to choose from when you add an expense" icon={Receipt}>
      <Folded label={`Show and change categories${cats.data ? ` (${cats.data.length})` : ""}`}>
        <ErrorBox error={err} />
        <form onSubmit={add} className="flex gap-2">
          <Input placeholder="New category, e.g. Ferry" value={name} onChange={(e) => setName(e.target.value)} aria-label="New expense category" />
          <Button type="submit" disabled={!name.trim()}>Add</Button>
        </form>
        <ul className="-my-1 divide-y">
          {cats.data?.map((c) => (
            <li key={c.id} className="flex flex-wrap items-center justify-between gap-2 py-2">
              <span className={c.archived ? "text-muted-foreground line-through" : ""}>{c.name}</span>
              <span className="flex flex-wrap items-center gap-1">
                <label className="mr-2 flex items-center gap-1.5 text-xs text-muted-foreground">
                  <input type="checkbox" className="size-4 accent-primary" checked={c.shared} onChange={() => save({ ...c, shared: !c.shared })} />
                  Shared
                </label>
                <Button variant="ghost" size="icon" aria-label={`Rename ${c.name}`} onClick={() => setEdit({ ...c })}><Pencil /></Button>
                <Button variant="ghost" size="sm" onClick={() => save({ ...c, archived: !c.archived })}>{c.archived ? "Restore" : "Hide"}</Button>
              </span>
            </li>
          ))}
        </ul>
        <p className="text-xs text-muted-foreground">
          People you share a vehicle with see and can add expenses only in <strong>Shared</strong> categories (for example tolls and washes). Others, like insurance and loan payments, stay private to you. Hidden categories stay on past entries.
        </p>
      </Folded>
      <Dialog open={!!edit} onClose={() => setEdit(null)} title="Rename category">
        {edit && (
          <form className="grid gap-3" onSubmit={(e) => { e.preventDefault(); save(edit); }}>
            <Input value={edit.name} onChange={(e) => setEdit({ ...edit, name: e.target.value })} aria-label="Name" autoFocus />
            <Button type="submit">Save</Button>
          </form>
        )}
      </Dialog>
    </TitledBox>
  );
}

function QuickPickCard() {
  const d = useFuelDefaults();
  const qc = useQueryClient();
  const [err, setErr] = React.useState<unknown>(null);
  const remove = async (path: string) => {
    try { await del(path); qc.invalidateQueries({ queryKey: ["fuel-defaults"] }); } catch (e) { setErr(e); }
  };
  const List = ({ title, items, kind }: { title: string; items: { id: number; name: string }[]; kind: "stations" | "grades" }) => (
    <div>
      <h3 className="mb-2 font-medium">{title}</h3>
      {items.length === 0 ? <p className="text-muted-foreground">None yet. They're remembered as you log fill-ups.</p> : (
        <div className="flex flex-wrap gap-2">
          {items.map((x) => (
            <span key={x.id} className="inline-flex items-center gap-1 rounded-full border px-3 py-1">
              {x.name}
              <button type="button" aria-label={`Forget ${x.name}`} onClick={() => remove(`api/fuel/${kind}/${x.id}`)} className="text-muted-foreground hover:text-destructive">
                <Trash2 className="size-3.5" />
              </button>
            </span>
          ))}
        </div>
      )}
    </div>
  );
  return (
    <TitledBox title="Stations and fuel grades" hint="Remembered from your fill-ups, to pick again" icon={Fuel} className="lg:col-span-full">
      <div className="grid gap-4 text-sm">
        <ErrorBox error={err} />
        {d.isLoading ? <Loading /> : (
          <>
            <List title="Stations" items={d.data?.stations ?? []} kind="stations" />
            <List title="Fuel grades" items={d.data?.grades ?? []} kind="grades" />
          </>
        )}
        <p className="text-xs text-muted-foreground">Removing one only removes it from quick-pick; past fill-ups keep their text.</p>
      </div>
    </TitledBox>
  );
}
