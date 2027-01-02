import { More } from "@/components/ui/menu";
import { loadError } from "@/lib/loadError";
import { APP_NAME } from "@/lib/brand";
import { numberReader, parseNumber, UNREADABLE_WHOLE } from "@/lib/numbers";
import * as React from "react";
import { useForm } from "react-hook-form";
import { useSearchParams } from "react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Archive, Bot, CalendarClock, Code, CloudUpload, Copy, Download, History, KeyRound, Loader2, Lock, Mail, Plus, RotateCcw, Send, ShieldCheck, Trash2, Upload, UserPlus, Users } from "lucide-react";
import { api, ApiError, apiUrl, applyFieldErrors, del, ensureStepUp, get, patch, post, put } from "@/lib/api";
import { bytes, dateTime } from "@/lib/format";
import type { ApiKey, User } from "@/lib/types";
import { useUser } from "@/features/auth/auth";
import { Button } from "@/components/ui/button";
import { TitledBox } from "@/components/ui/titled-box";
import { cn } from "@/lib/utils";
import { Dialog, useConfirm } from "@/components/ui/dialog";
import { ConnectedAppList, useConnectedApps } from "@/features/connect/ConnectedApps";
import { Checkbox, Input, Select } from "@/components/ui/input";
import { Badge, ErrorBox, Field, Loading, Notice, PageHeader, Tabs } from "@/components/ui/misc";
import { StepUpProvider } from "./StepUp";
import { AuditTab } from "./AuditLog";
import { ProxyTab } from "./ProxyCheck";
import { SystemTab } from "./SystemStats";
import { FeaturesTab } from "./Features";
import { VehicleAccessForm, vehicleAccessLabel } from "./VehicleAccess";

type Tab = "users" | "features" | "email" | "api" | "backup" | "audit" | "proxy" | "system";

type SystemSettings = {
  smtp: {
    enabled: boolean; host: string; port: number; tls_mode: "starttls" | "tls" | "none"; username: string;
    from_name: string; from_email: string; skip_verify: boolean; password_set: boolean;
  };
  api_enabled: boolean;
  mcp_enabled: boolean;
  mcp_url: string;
  app_signin_enabled: boolean;
  app_signin_possible: boolean;
  sso: { oidc_enabled: boolean; saml_enabled: boolean; password_login_enabled: boolean };
  version: string;
};

const useSystem = () => useQuery({ queryKey: ["admin", "settings"], queryFn: () => get<SystemSettings>("api/admin/settings") });
const useUsers = () => useQuery({ queryKey: ["admin", "users"], queryFn: () => get<User[]>("api/admin/users") });

export function AdminPage() {
  const [tab, setTab] = React.useState<Tab>(useSearchParams()[0].get("tab") === "features" ? "features" : "users");
  const sys = useSystem();
  return (
    <StepUpProvider>
      <PageHeader title="Administration" description={sys.data ? `Version ${sys.data.version}` : undefined} tabs={
        <Tabs<Tab>
          value={tab}
          onChange={setTab}
          tabs={[
            { value: "users", label: "Users" },
            { value: "features", label: "Features" },
            { value: "email", label: "Email (SMTP)" },
            { value: "api", label: "API & AI" },
            { value: "backup", label: "Backup" },
            { value: "audit", label: "Audit Log" },
            { value: "proxy", label: "Reverse Proxy" },
            { value: "system", label: "System" },
          ]}
        />
      } />
      <div className="sections">
        {tab === "users" && <UsersTab />}
        {tab === "features" && <FeaturesTab />}
        {tab === "email" && <EmailTab />}
        {tab === "api" && <ApiTab />}
        {tab === "backup" && <BackupTab />}
        {tab === "audit" && <AuditTab />}
        {tab === "proxy" && <ProxyTab />}
        {tab === "system" && <SystemTab />}
      </div>
    </StepUpProvider>
  );
}

// ---------- Users ----------

function UsersTab() {
  const me = useUser();
  const users = useUsers();
  const qc = useQueryClient();
  const confirm = useConfirm();
  const [creating, setCreating] = React.useState(false);
  const [resetPw, setResetPw] = React.useState<User | null>(null);
  const [access, setAccess] = React.useState<User | null>(null);
  const [err, setErr] = React.useState<unknown>(null);
  const refresh = () => qc.invalidateQueries({ queryKey: ["admin", "users"] });
  // The server refuses to remove the last active admin; hide that dead end in the UI too.
  const activeAdmins = users.data?.filter((u) => u.role === "admin" && !u.disabled).length ?? 0;
  const isLastAdmin = (u: User) => u.role === "admin" && !u.disabled && activeAdmins <= 1;
  const act = async (fn: () => Promise<unknown>) => {
    setErr(null);
    try { await fn(); refresh(); } catch (e) { setErr(e); }
  };

  return (
    <>
      <TitledBox title="Users" hint="Who can sign in, and which vehicles they see" icon={Users}
        aside={<Button size="sm" onClick={() => setCreating(true)}><UserPlus /> Add user</Button>}>
      <ErrorBox error={err} />
      {users.isLoading ? <Loading /> : loadError(users) ? <ErrorBox error={loadError(users)} /> : (
        <ul className="-my-2.5 divide-y md:-my-4">
          {users.data!.map((u) => (
            <li key={u.id} className={cn("flex flex-wrap items-center justify-between gap-3 py-3", u.disabled && "text-muted-foreground")}>
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2 font-medium wrap-anywhere">
                  {u.username}
                  {u.role === "admin" && <Badge>Admin</Badge>}
                  {u.disabled && <Badge variant="destructive">Disabled</Badge>}
                  {u.mfa_method !== "none" && <Badge variant="success">2FA</Badge>}
                  {u.id === me.id && <Badge variant="outline">You</Badge>}
                </div>
                <div className="text-xs text-muted-foreground">
                  {u.email ?? "no email"}{u.email && !u.email_verified ? " (unverified)" : ""}, created {dateTime(u.created_at)}
                  {!u.has_password && ", SSO only"}
                  {vehicleAccessLabel(u.vehicle_access) && <>, {vehicleAccessLabel(u.vehicle_access)}</>}
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-1">
                <Button size="sm" variant="outline" onClick={() => setAccess(u)}>Vehicle access</Button>
                <More name={`More for ${u.username}`}>
                {isLastAdmin(u) ? (
                  <span className="px-2 py-1 text-xs text-muted-foreground" title="Make another account an admin first, so someone can still manage the app.">
                    Only admin, role can't be removed
                  </span>
                ) : (
                  <Button size="sm" variant="outline" onClick={() => {
                    if (u.role === "admin" && u.id === me.id &&
                      !confirm("Remove your own admin role? You'll lose access to this Administration page straight away.")) return;
                    void act(async () => {
                      await patch(`api/admin/users/${u.id}`, { role: u.role === "admin" ? "user" : "admin" });
                      if (u.id === me.id) await qc.invalidateQueries({ queryKey: ["me"] });
                    });
                  }}>
                    {u.role === "admin" ? "Remove admin role" : "Make admin"}
                  </Button>
                )}
                {u.id !== me.id && (
                  <Button size="sm" variant="outline" onClick={() => act(() => patch(`api/admin/users/${u.id}`, { disabled: !u.disabled }))}>
                    {u.disabled ? "Enable" : "Disable"}
                  </Button>
                )}
                <Button size="sm" variant="outline" onClick={() => setResetPw(u)}>Reset password</Button>
                {u.mfa_method !== "none" && u.id !== me.id && (
                  <Button size="sm" variant="outline" onClick={() => confirm(`Remove two-factor from ${u.username}? They'll sign in with only a password until they set it up again.`) &&
                    act(() => patch(`api/admin/users/${u.id}`, { reset_mfa: true }))}>
                    Reset 2FA
                  </Button>
                )}
                {u.id !== me.id && (
                  <Button size="sm" variant="ghost"
                    onClick={() => confirm(`Delete ${u.username} and ALL of their vehicles and records? This cannot be undone.`) && act(() => del(`api/admin/users/${u.id}`))}>
                    <Trash2 /> Delete
                  </Button>
                )}
                </More>
              </div>
            </li>
          ))}
        </ul>
      )}
      </TitledBox>
      <Dialog open={creating} onClose={() => setCreating(false)} title="Add user">
        {creating && <CreateUserForm onDone={() => { setCreating(false); refresh(); }} />}
      </Dialog>
      <Dialog open={!!access} onClose={() => setAccess(null)} title={`Vehicle access for ${access?.username ?? ""}`} wide>
        {access && <VehicleAccessForm user={access} onDone={() => setAccess(null)} />}
      </Dialog>
      <Dialog open={!!resetPw} onClose={() => setResetPw(null)} title={`Reset password for ${resetPw?.username ?? ""}`}>
        {resetPw && <ResetPasswordForm user={resetPw} onDone={() => { setResetPw(null); refresh(); }} />}
      </Dialog>
    </>
  );
}

// What each role can do. Keep in step with the admin-only routes in internal/app/routes.go.
const ROLE_DESCRIPTIONS: Record<string, string> = {
  user: "Manages only their own vehicles, fill-ups, service records, upgrades and reminders, and their own account settings. Can't see anyone else's data or change server settings.",
  admin: "Everything a user can do, plus: add, change and remove accounts; set up email (SMTP) and API access; create and revoke API keys; read the audit log; and download or restore full backups, which contain every account's data.",
};

function CreateUserForm({ onDone }: { onDone: () => void }) {
  const [err, setErr] = React.useState<string | null>(null);
  const { register, handleSubmit, setError, formState, watch } = useForm({ defaultValues: { username: "", email: "", password: "", role: "user" } });
  const submit = handleSubmit(async (v) => {
    setErr(null);
    try { await post("api/admin/users", v); onDone(); } catch (e) { const m = applyFieldErrors(e, setError); if (m) setErr(m); }
  });
  const role = watch("role");
  const e = formState.errors;
  return (
    <form onSubmit={submit} className="grid gap-3" noValidate>
      {err && <ErrorBox error={new Error(err)} />}
      <Field label="Username" htmlFor="nu_name" error={e.username?.message}><Input id="nu_name" autoComplete="off" {...register("username")} /></Field>
      <Field label="Email (optional)" htmlFor="nu_email" error={e.email?.message}><Input id="nu_email" type="email" autoComplete="off" {...register("email")} /></Field>
      <Field label="Initial password" htmlFor="nu_pw" error={e.password?.message} hint="At least 15 characters. Share it securely; they can change it in Settings.">
        <Input id="nu_pw" type="password" autoComplete="new-password" {...register("password")} />
      </Field>
      <Field label="Role" htmlFor="nu_role" error={e.role?.message} hint={<span id="nu_role_desc" aria-live="polite">{ROLE_DESCRIPTIONS[role] ?? ""}</span>}>
        <Select id="nu_role" aria-describedby="nu_role_desc" {...register("role")}><option value="user">User</option><option value="admin">Admin</option></Select>
      </Field>
      <Button type="submit" disabled={formState.isSubmitting}>Create user</Button>
    </form>
  );
}

function ResetPasswordForm({ user, onDone }: { user: User; onDone: () => void }) {
  const [err, setErr] = React.useState<string | null>(null);
  const { register, handleSubmit, setError, formState } = useForm({ defaultValues: { password: "" } });
  const submit = handleSubmit(async (v) => {
    setErr(null);
    try { await patch(`api/admin/users/${user.id}`, { password: v.password }); onDone(); } catch (e) { const m = applyFieldErrors(e, setError); if (m) setErr(m); }
  });
  return (
    <form onSubmit={submit} className="grid gap-3" noValidate>
      {err && <ErrorBox error={new Error(err)} />}
      <Field label="New password" htmlFor="rp_pw" error={formState.errors.password?.message} hint="Signs the user out everywhere.">
        <Input id="rp_pw" type="password" autoComplete="new-password" {...register("password")} />
      </Field>
      <Button type="submit" disabled={formState.isSubmitting}>Set password</Button>
    </form>
  );
}

// ---------- Email ----------

function EmailTab() {
  const sys = useSystem();
  if (sys.isLoading) return <Loading />;
  if (loadError(sys)) return <ErrorBox error={loadError(sys)} />;
  return <SMTPForm settings={sys.data!.smtp} />;
}

function SMTPForm({ settings }: { settings: SystemSettings["smtp"] }) {
  const qc = useQueryClient();
  const me = useUser();
  const [ok, setOk] = React.useState<string | null>(null);
  const [err, setErr] = React.useState<string | null>(null);
  const [testTo, setTestTo] = React.useState(me.email ?? "");
  const [testOk, setTestOk] = React.useState<string | null>(null);
  const [testErr, setTestErr] = React.useState<unknown>(null);
  const { register, handleSubmit, setError, formState, watch, setValue } = useForm({
    defaultValues: { ...settings, port: String(settings.port || 587), password: "", clear_password: false },
  });
  const mode = watch("tls_mode");
  const skip = watch("skip_verify");
  const submit = handleSubmit(async (v) => {
    setOk(null); setErr(null);
    const { clear_password, password_set: _ps, ...rest } = v;
    void _ps;
    const port = parseNumber(v.port, "whole");
    if (port === undefined) {
      setError("port", { message: UNREADABLE_WHOLE });
      return;
    }
    try {
      await put("api/admin/settings/smtp", {
        ...rest, port: port ?? 0,
        password: clear_password ? "" : v.password ? v.password : null,
      });
      qc.invalidateQueries({ queryKey: ["admin", "settings"] });
      qc.invalidateQueries({ queryKey: ["me"] });
      setValue("password", "");
      setOk("Saved.");
    } catch (e) { setErr(e instanceof Error ? e.message : String(e)); }
  });
  const test = async () => {
    setTestOk(null); setTestErr(null);
    try { await post("api/admin/settings/smtp/test", { to: testTo }); setTestOk(`Test email sent to ${testTo}.`); }
    catch (e) { setTestErr(e); }
  };
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      <TitledBox title="Outgoing email" hint="The mail server the app sends through" icon={Mail}>
        <form onSubmit={submit} className="grid gap-3" noValidate>
          <p className="text-sm text-muted-foreground">Used for email sign-in codes, address verification and service reminders.</p>
          {err && <ErrorBox error={new Error(err)} />}
          {ok && <Notice>{ok}</Notice>}
          <Checkbox label="Enable email" {...register("enabled")} />
          <div className="grid gap-3 sm:grid-cols-[1fr_8rem_12rem]">
            <Field label="SMTP host" htmlFor="s_host"><Input id="s_host" placeholder="smtp.example.com" {...register("host")} /></Field>
            <Field label="Port" htmlFor="s_port" error={formState.errors.port?.message}><Input id="s_port" inputMode="numeric" {...register("port")} /></Field>
            <Field label="Security" htmlFor="s_tls">
              <Select id="s_tls" {...register("tls_mode")}>
                <option value="starttls">STARTTLS (587)</option>
                <option value="tls">TLS (465)</option>
                <option value="none">None (local relay only)</option>
              </Select>
            </Field>
          </div>
          {mode === "none" && <Notice className="border border-warning/50">Without TLS, messages and the SMTP password cross the network in clear text. Use this only for a relay on a trusted local network.</Notice>}
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label="Username" htmlFor="s_user"><Input id="s_user" autoComplete="off" {...register("username")} /></Field>
            <Field label="Password" htmlFor="s_pw" hint={settings.password_set ? "A password is stored (encrypted). Leave blank to keep it." : "Stored encrypted at rest."}>
              <Input id="s_pw" type="password" autoComplete="new-password" {...register("password")} />
            </Field>
            <Field label="From name" htmlFor="s_fname"><Input id="s_fname" placeholder={APP_NAME} {...register("from_name")} /></Field>
            <Field label="From address" htmlFor="s_femail"><Input id="s_femail" type="email" placeholder="vet@example.com" {...register("from_email")} /></Field>
          </div>
          {settings.password_set && <Checkbox label="Remove the stored password" {...register("clear_password")} />}
          <Checkbox label="Skip certificate verification (self-signed relay)" {...register("skip_verify")} />
          {skip && <Notice className="border border-warning/50">Skipping verification lets anyone on the network path impersonate your mail server and read the password. Prefer adding a proper certificate.</Notice>}
          <Button type="submit" disabled={formState.isSubmitting} className="justify-self-start">Save email settings</Button>
        </form>
      </TitledBox>
      <TitledBox title="Send a test" hint="Check that the saved settings work" icon={Send}>
        {testErr ? <div className="mb-3"><ErrorBox error={testErr} /></div> : null}
        {testOk && <Notice className="mb-3">{testOk}</Notice>}
        <div className="flex flex-wrap items-end gap-2">
          <Field label="Send a test to" htmlFor="s_test"><Input id="s_test" type="email" value={testTo} onChange={(e) => setTestTo(e.target.value)} className="w-72 max-w-full" /></Field>
          <Button variant="outline" onClick={test} disabled={!testTo}>Send test email</Button>
        </div>
      </TitledBox>
    </div>
  );
}

// ---------- API ----------

const OnOff = ({ on }: { on: boolean }) => on ? <Badge variant="success">Enabled</Badge> : <Badge variant="secondary">Disabled</Badge>;

function ApiTab() {
  const sys = useSystem();
  const users = useUsers();
  const qc = useQueryClient();
  const confirm = useConfirm();
  const keys = useQuery({ queryKey: ["admin", "api-keys"], queryFn: () => get<ApiKey[]>("api/admin/api-keys") });
  const [creating, setCreating] = React.useState<"api" | "assistant" | null>(null);
  const [created, setCreated] = React.useState<ApiKey | null>(null);
  const [err, setErr] = React.useState<unknown>(null);
  const now = Date.now() / 1000;

  const toggle = async () => {
    setErr(null);
    try { await put("api/admin/settings/api", { enabled: !sys.data!.api_enabled }); qc.invalidateQueries({ queryKey: ["admin", "settings"] }); }
    catch (e) { setErr(e); }
  };
  const toggleAssistants = async () => {
    setErr(null);
    try { await put("api/admin/settings/mcp", { enabled: !sys.data!.mcp_enabled }); qc.invalidateQueries({ queryKey: ["admin", "settings"] }); }
    catch (e) { setErr(e); }
  };
  const toggleSignin = async () => {
    setErr(null);
    try { await put("api/admin/settings/app-signin", { enabled: !sys.data!.app_signin_enabled }); qc.invalidateQueries({ queryKey: ["admin", "settings"] }); }
    catch (e) { setErr(e); }
  };
  const apps = useConnectedApps(true);
  const revoke = async (k: ApiKey) => {
    if (!confirm(`Revoke "${k.name}"? Anything using it stops working immediately.`)) return;
    try { await del(`api/admin/api-keys/${k.id}`); qc.invalidateQueries({ queryKey: ["admin", "api-keys"] }); } catch (e) { setErr(e); }
  };

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      <ErrorBox error={err} />
      <TitledBox title="External API" hint="For scripts and home automation" icon={Code} note={sys.data && <OnOff on={sys.data.api_enabled} />}>
        <div className="grid gap-3 text-sm">
          <p className="text-muted-foreground">
            Lets other programs (scripts, home automation) read or write data with an API key sent as
            <code className="mx-1 rounded bg-muted px-1">Authorization: Bearer &lt;key&gt;</code>.
            Keys act as the user they belong to, never with admin rights. See the{" "}
            <a className="text-primary underline" href={apiUrl("api/openapi.yaml")} target="_blank" rel="noreferrer">OpenAPI description</a>.
          </p>
          <div className="flex flex-wrap items-center gap-3">
            <Button variant="outline" size="sm" onClick={toggle} disabled={!sys.data}>{sys.data?.api_enabled ? "Turn off API access" : "Turn on API access"}</Button>
          </div>
        </div>
      </TitledBox>
      <TitledBox title="AI assistants" hint="Let an AI app answer questions about your vehicles" icon={Bot} note={sys.data && <OnOff on={sys.data.mcp_enabled} />}>
        <div className="grid gap-3 text-sm">
          <p className="text-muted-foreground">
            Lets an AI app that supports MCP answer questions about one user&rsquo;s vehicles. It can read, not change
            anything, and never gets documents, photos, VINs, plates or account settings.
          </p>
          <Notice>Whatever an assistant reads goes to the company that runs its model. A model on your own hardware keeps it at home.</Notice>
          <div className="flex flex-wrap items-center gap-3">
            <Button variant="outline" size="sm" onClick={toggleAssistants} disabled={!sys.data}>{sys.data?.mcp_enabled ? "Turn off AI assistants" : "Turn on AI assistants"}</Button>
            <Button size="sm" onClick={() => setCreating("assistant")}><Plus /> New assistant key</Button>
          </div>
          {sys.data?.mcp_enabled && (
            <p className="wrap-anywhere">
              In the AI app, add an MCP server with the address <code className="rounded bg-muted px-1">{sys.data.mcp_url}</code> and
              send the key as <code className="rounded bg-muted px-1">Authorization: Bearer &lt;key&gt;</code>.{" "}
              <a className="text-primary underline" href="https://github.com/Drivestead/drivestead/blob/main/docs/AI-ASSISTANTS.md" target="_blank" rel="noreferrer">Setup for each app</a>.
            </p>
          )}
          {sys.data?.mcp_enabled && (
            <div className="grid gap-3 border-t pt-3">
              <div>
                <p className="font-medium">Sign-in for cloud apps</p>
                <p className="text-muted-foreground">
                  For apps that can&rsquo;t take a key, such as Claude, ChatGPT and Gemini. It opens sign-in addresses anyone
                  can reach. Each user approves their own apps.
                </p>
              </div>
              <div className="flex flex-wrap items-center gap-3">
                <OnOff on={sys.data.app_signin_enabled} />
                <Button variant="outline" size="sm" onClick={toggleSignin} disabled={!sys.data.app_signin_possible && !sys.data.app_signin_enabled}>
                  {sys.data.app_signin_enabled ? "Turn off app sign-in" : "Allow apps to sign in"}
                </Button>
              </div>
              {!sys.data.app_signin_possible && <p className="text-muted-foreground">Needs an https:// address.</p>}
            </div>
          )}
          {!!apps.data?.length && (
            <div className="border-t pt-3">
              <p className="font-medium">Connected apps</p>
              <ConnectedAppList apps={apps.data} admin />
            </div>
          )}
        </div>
      </TitledBox>
      <TitledBox title="API keys" hint="Each one acts as the user it belongs to" icon={KeyRound}
        aside={<Button size="sm" onClick={() => setCreating("api")}><Plus /> New API key</Button>}>
        <div className="text-sm">
          {keys.isLoading ? <Loading /> : !keys.data?.length ? <p className="text-muted-foreground">No keys yet.</p> : (
            <ul className="divide-y">
              {keys.data.map((k) => {
                const expired = k.expires_at < now;
                return (
                  <li key={k.id} className={`flex flex-wrap items-center justify-between gap-2 py-2 ${k.revoked_at || expired ? "text-muted-foreground" : ""}`}>
                    <div className="min-w-0 wrap-anywhere">
                      <div className="flex flex-wrap items-center gap-2 font-medium">
                        {k.name}
                        <Badge variant="outline">{k.assistant ? "AI assistant" : k.scope}</Badge>
                        {k.revoked_at ? <Badge variant="destructive">Revoked</Badge> : expired ? <Badge variant="secondary">Expired</Badge> : null}
                      </div>
                      <div className="text-xs text-muted-foreground">
                        <span className="font-mono">vet_{k.prefix}_…</span>, acts as {k.username}, expires {dateTime(k.expires_at)}
                        {k.last_used_at ? `, last used ${dateTime(k.last_used_at)}${k.last_used_ip ? ` from ${k.last_used_ip}` : ""}` : ", never used"}
                      </div>
                    </div>
                    {!k.revoked_at && <Button variant="ghost" size="sm" onClick={() => revoke(k)}>Revoke</Button>}
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      </TitledBox>
      <Dialog open={!!creating} onClose={() => setCreating(null)} title={creating === "assistant" ? "New assistant key" : "New API key"}>
        {creating && <CreateKeyForm assistant={creating === "assistant"} users={users.data ?? []} onCreated={(k) => { setCreating(null); setCreated(k); qc.invalidateQueries({ queryKey: ["admin", "api-keys"] }); }} />}
      </Dialog>
      <Dialog open={!!created} onClose={() => setCreated(null)} title="Copy your key">
        {created?.key && <ShowKey value={created.key} onClose={() => setCreated(null)} />}
      </Dialog>
    </div>
  );
}

function CreateKeyForm({ assistant, users, onCreated }: { assistant: boolean; users: User[]; onCreated: (k: ApiKey) => void }) {
  const me = useUser();
  const [err, setErr] = React.useState<string | null>(null);
  const { register, handleSubmit, setError, formState } = useForm({
    defaultValues: { name: "", user_id: String(me.id), scope: "read", expires_in_days: "90" },
  });
  const submit = handleSubmit(async (v) => {
    setErr(null);
    try {
      onCreated(await post<ApiKey>("api/admin/api-keys", { ...v, assistant, user_id: Number(v.user_id), expires_in_days: Number(v.expires_in_days) }));
    } catch (e) { const m = applyFieldErrors(e, setError); if (m) setErr(m); }
  });
  const e = formState.errors;
  return (
    <form onSubmit={submit} className="grid gap-3" noValidate>
      {err && <ErrorBox error={new Error(err)} />}
      <Field label="Name" htmlFor="k_name" error={e.name?.message} hint={assistant ? "Which app will use it, e.g. Claude Code on my laptop" : "What will use it, e.g. Home Assistant"}><Input id="k_name" {...register("name")} /></Field>
      <Field label="Acts as user" htmlFor="k_user" error={e.user_id?.message} hint="The key sees only this user's vehicles and records.">
        <Select id="k_user" {...register("user_id")}>{users.filter((u) => !u.disabled).map((u) => <option key={u.id} value={u.id}>{u.username}</option>)}</Select>
      </Field>
      <div className="grid grid-cols-2 gap-3">
        {!assistant && (
          <Field label="Access" htmlFor="k_scope" error={e.scope?.message}>
            <Select id="k_scope" {...register("scope")}><option value="read">Read only</option><option value="write">Read and write</option></Select>
          </Field>
        )}
        <Field label="Expires after" htmlFor="k_exp" error={e.expires_in_days?.message}>
          <Select id="k_exp" {...register("expires_in_days")}>
            <option value="7">7 days</option><option value="30">30 days</option><option value="90">90 days</option>
            <option value="180">180 days</option><option value="365">1 year (maximum)</option>
          </Select>
        </Field>
      </div>
      <Notice>{assistant
        ? "This key only reads, and only works for AI assistants. The app stores it, often in a plain file, so give it a short life."
        : "Prefer read-only keys. For an AI assistant, use an assistant key instead."}</Notice>
      <Button type="submit" disabled={formState.isSubmitting}>Create key</Button>
    </form>
  );
}

function ShowKey({ value, onClose }: { value: string; onClose: () => void }) {
  const [copied, setCopied] = React.useState(false);
  return (
    <div className="grid gap-3">
      <Notice>This is the only time the key is shown. Store it in a password manager or secret store.</Notice>
      <code className="block break-all rounded-md border bg-muted p-3 font-mono text-sm">{value}</code>
      <div className="flex gap-2">
        <Button variant="outline" onClick={async () => { await navigator.clipboard.writeText(value); setCopied(true); }}><Copy /> {copied ? "Copied" : "Copy"}</Button>
        <Button onClick={onClose}>Done</Button>
      </div>
    </div>
  );
}

// ---------- Backup ----------

type BackupSettings = {
  enabled: boolean; frequency: "daily" | "weekly"; weekday: number; time: string; timezone: string;
  keep_last: number; keep_weekly: number; keep_monthly: number; keep_pre_upgrade: number;
  encrypt: boolean; alert_email: boolean; saved_at: number; passphrase_set: boolean;
};
type BackupEntry = {
  name: string; kind: "scheduled" | "manual" | "pre-upgrade"; created_at_unix: number; size: number;
  sha256?: string; verified: boolean; encrypted: boolean; app_version?: string;
};
type BackupState = {
  settings: BackupSettings;
  status: { last_success_at: number; last_success_name: string; last_error_at: number; last_error: string; last_scheduled_ok: boolean };
  dir: string; warning: string; running: boolean; backups: BackupEntry[];
  space_needed: number; free_bytes: number | null; next_run: number | null;
  alert_recipients: number; email_configured: boolean;
};

const WEEKDAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

const timeZones = (() => {
  try { return (Intl as unknown as { supportedValuesOf(k: string): string[] }).supportedValuesOf("timeZone"); }
  catch { return [] as string[]; }
})();

const useBackups = () => useQuery({
  queryKey: ["admin", "backups"],
  queryFn: () => get<BackupState>("api/admin/backups"),
  refetchInterval: (q) => (q.state.data?.running ? 1500 : false),
});

function BackupTab() {
  const q = useBackups();
  if (q.isLoading) return <Loading />;
  if (loadError(q)) return <ErrorBox error={loadError(q)} />;
  const st = q.data!;
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      <LocalBackupsCard st={st} />
      <CloudBackupCard />
      <BackupScheduleCard st={st} />
      <OnDemandBackupCards />
    </div>
  );
}

function LocalBackupsCard({ st }: { st: BackupState }) {
  const qc = useQueryClient();
  const [err, setErr] = React.useState<unknown>(null);
  const runNow = async () => {
    setErr(null);
    try { await post("api/admin/backups"); }
    catch (e) { setErr(e); }
    qc.invalidateQueries({ queryKey: ["admin", "backups"] });
  };
  const s = st.status;
  const lastFailed = s.last_error_at > s.last_success_at;
  const low = st.free_bytes != null && st.free_bytes < st.space_needed;
  return (
    <TitledBox title="Local backups" hint="Copies kept on this server" icon={Archive} aside={<Button size="sm" onClick={runNow} disabled={st.running}>
          {st.running ? <Loader2 className="animate-spin" /> : <Archive />} {st.running ? "Backing up…" : "Back up now"}
        </Button>}>
      <div className="grid gap-3 text-sm">
        {st.warning && <Notice className="border border-warning/50"><span className="font-medium">Backup location: </span>{st.warning}</Notice>}
        <ErrorBox error={err} />
        <dl className="grid gap-x-6 gap-y-2 sm:grid-cols-2">
          <div><dt className="text-muted-foreground">Folder</dt><dd className="font-mono text-xs break-all">{st.dir}</dd></div>
          <div>
            <dt className="text-muted-foreground">Free space</dt>
            <dd className={low ? "font-medium text-destructive" : ""}>
              {bytes(st.free_bytes)} {low && `(about ${bytes(st.space_needed)} needed for the next backup)`}
            </dd>
          </div>
          <div>
            <dt className="text-muted-foreground">Last successful backup</dt>
            <dd>{s.last_success_at ? dateTime(s.last_success_at) : "Never"}</dd>
          </div>
          <div>
            <dt className="text-muted-foreground">Next scheduled backup</dt>
            <dd>{st.settings.enabled ? (st.next_run ? dateTime(st.next_run) : "—") : "Schedule is off"}</dd>
          </div>
        </dl>
        {lastFailed && s.last_error && (
          <div role="alert" className="flex items-start gap-2 rounded-md border border-destructive/40 bg-destructive/10 p-3 text-destructive">
            <AlertTriangle className="mt-0.5 size-4 shrink-0" />
            <span>Last backup failed {dateTime(s.last_error_at)}: {s.last_error}</span>
          </div>
        )}
        <SavedBackups st={st} />
      </div>
    </TitledBox>
  );
}

function kindBadge(k: BackupEntry["kind"]) {
  const v = k === "scheduled" ? "secondary" : k === "manual" ? "default" : "outline";
  return <Badge variant={v}>{k === "pre-upgrade" ? "pre-upgrade" : k}</Badge>;
}

function SavedBackups({ st }: { st: BackupState }) {
  const qc = useQueryClient();
  const cloud = useCloud();
  const cloudOn = cloud.data?.settings.enabled ?? false;
  const confirm = useConfirm();
  const [err, setErr] = React.useState<unknown>(null);
  const [msg, setMsg] = React.useState<string | null>(null);
  const [busy, setBusy] = React.useState<string | null>(null);
  const [ask, setAsk] = React.useState<{ entry: BackupEntry; action: "restore" | "verify" } | null>(null);
  const refresh = () => qc.invalidateQueries({ queryKey: ["admin", "backups"] });

  const download = async (e: BackupEntry) => {
    setErr(null);
    try {
      if (!(await ensureStepUp())) return;
      const a = document.createElement("a");
      a.href = apiUrl(`api/admin/backups/${encodeURIComponent(e.name)}/download`);
      a.download = e.name;
      document.body.appendChild(a); a.click(); a.remove();
    } catch (ex) { setErr(ex); }
  };

  const verify = async (e: BackupEntry, passphrase = "") => {
    setErr(null); setMsg(null); setBusy(e.name);
    try {
      await post(`api/admin/backups/${encodeURIComponent(e.name)}/verify`, { passphrase });
      setMsg(`${e.name} passed verification: checksum, file list and database integrity.`);
      setAsk(null);
    } catch (ex) {
      if (ex instanceof ApiError && ex.fields.passphrase) setAsk({ entry: e, action: "verify" });
      else setErr(ex);
    } finally { setBusy(null); }
  };

  const restore = async (e: BackupEntry, passphrase = "", confirmed = false) => {
    if (!confirmed && !confirm(`Restore from ${e.name}? ALL current data (every user, vehicle, record and photo) will be replaced. Everyone is signed out and remembered devices are forgotten. Passwords and accounts go back to how they were in the backup. The current data is kept in a pre-restore folder inside /data.`)) return;
    setErr(null); setMsg(null); setBusy(e.name);
    try {
      const r = await post<{ message: string }>(`api/admin/backups/${encodeURIComponent(e.name)}/restore`, { passphrase });
      setAsk(null);
      setMsg(r.message);
      window.setTimeout(() => { window.location.href = new URL("login", document.baseURI).toString(); }, 8000);
    } catch (ex) {
      if (ex instanceof ApiError && ex.fields.passphrase) setAsk({ entry: e, action: "restore" });
      else setErr(ex);
      setBusy(null);
    }
  };

  const upload = async (e: BackupEntry) => {
    setErr(null); setMsg(null);
    try {
      await post(`api/admin/backups/${encodeURIComponent(e.name)}/upload`);
      setMsg("Copying to cloud storage. The result appears under Cloud copies below.");
      qc.invalidateQueries({ queryKey: ["admin", "cloud"] });
    } catch (ex) { setErr(ex); }
  };

  const remove = async (e: BackupEntry) => {
    if (!confirm(`Delete ${e.name}? This can't be undone.`)) return;
    setErr(null); setMsg(null);
    try { await del(`api/admin/backups/${encodeURIComponent(e.name)}`); refresh(); }
    catch (ex) { setErr(ex); }
  };

  return (
    <div className="grid gap-3 border-t pt-4">
      <h3 className="font-medium">Saved backups</h3>
      <ErrorBox error={err} />
      {msg && <Notice>{msg}</Notice>}
      {st.backups.length === 0 ? (
        <p className="text-muted-foreground">No backups in the folder yet. Use <span className="font-medium">Back up now</span> or turn on the schedule below.</p>
      ) : (
        <ul className="divide-y">
          {st.backups.map((e) => (
            <li key={e.name} className="flex flex-wrap items-center justify-between gap-2 py-2">
              <div className="grid min-w-0 gap-1">
                <span className="font-medium" title={e.name}>{dateTime(e.created_at_unix)}</span>
                <span className="flex flex-wrap items-center gap-1 text-xs text-muted-foreground">
                  {kindBadge(e.kind)}
                  {e.verified
                    ? <Badge variant="success" title={e.sha256 ? `SHA-256 ${e.sha256}` : undefined}><ShieldCheck className="mr-1 size-3" />verified</Badge>
                    : <Badge variant="warning">unverified</Badge>}
                  {e.encrypted && <Badge variant="outline"><Lock className="mr-1 size-3" />encrypted</Badge>}
                  <span className="ml-1">{bytes(e.size)}</span>
                </span>
              </div>
              <div className="flex gap-1">
                {cloudOn && e.verified && (
                  <Button size="icon" variant="ghost" title="Copy to cloud storage" aria-label={`Copy ${e.name} to cloud storage`} onClick={() => upload(e)}><CloudUpload /></Button>
                )}
                <Button size="icon" variant="ghost" title="Download" aria-label={`Download ${e.name}`} onClick={() => download(e)}><Download /></Button>
                <Button size="icon" variant="ghost" title="Verify again" aria-label={`Verify ${e.name}`} disabled={busy === e.name} onClick={() => verify(e)}><ShieldCheck /></Button>
                <Button size="icon" variant="ghost" title="Restore" aria-label={`Restore ${e.name}`} disabled={busy === e.name} onClick={() => restore(e)}><RotateCcw /></Button>
                <Button size="icon" variant="ghost" title="Delete" aria-label={`Delete ${e.name}`} onClick={() => remove(e)}><Trash2 /></Button>
              </div>
            </li>
          ))}
        </ul>
      )}
      <p className="text-xs text-muted-foreground">
        Every backup is read back and checked after it's written (checksum, file list and database integrity) before it appears here.
        Download, restore and delete ask for your password. Rotation only removes scheduled backups (and pre-upgrade ones beyond their limit), never manual ones and never the newest good backup.
      </p>
      {ask && (
        <PassphraseDialog
          name={ask.entry.name}
          action={ask.action}
          onClose={() => setAsk(null)}
          onSubmit={(p) => (ask.action === "restore" ? restore(ask.entry, p, true) : verify(ask.entry, p))}
        />
      )}
    </div>
  );
}

function PassphraseDialog({ name, action, onClose, onSubmit }: {
  name: string; action: "restore" | "verify"; onClose: () => void; onSubmit: (p: string) => Promise<void>;
}) {
  const [p, setP] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  return (
    <Dialog open onClose={onClose} title="Backup passphrase">
      <form className="grid gap-3" onSubmit={async (e) => { e.preventDefault(); setBusy(true); await onSubmit(p); setBusy(false); }}>
        <p className="text-sm text-muted-foreground">
          {name} can't be opened with a saved passphrase. Enter the passphrase it was made with to {action} it.
        </p>
        <Field label="Passphrase" htmlFor="bk_pp">
          <Input id="bk_pp" type="password" autoComplete="off" autoFocus value={p} onChange={(e) => setP(e.target.value)} />
        </Field>
        <div className="flex justify-end gap-2">
          <Button type="button" variant="outline" onClick={onClose}>Cancel</Button>
          <Button type="submit" disabled={!p || busy}>{action === "restore" ? "Restore" : "Verify"}</Button>
        </div>
      </form>
    </Dialog>
  );
}

type ScheduleForm = Omit<BackupSettings, "saved_at" | "passphrase_set" | "weekday" | "keep_last" | "keep_weekly" | "keep_monthly" | "keep_pre_upgrade"> & {
  weekday: string; keep_last: string; keep_weekly: string; keep_monthly: string; keep_pre_upgrade: string;
  passphrase: string; clear_passphrase: boolean;
};

function BackupScheduleCard({ st }: { st: BackupState }) {
  const qc = useQueryClient();
  const s = st.settings;
  const [ok, setOk] = React.useState<string | null>(null);
  const [err, setErr] = React.useState<string | null>(null);
  const { register, handleSubmit, formState, watch, setValue, setError } = useForm<ScheduleForm>({
    defaultValues: {
      enabled: s.enabled, frequency: s.frequency, weekday: String(s.weekday), time: s.time, timezone: s.timezone,
      keep_last: String(s.keep_last), keep_weekly: String(s.keep_weekly), keep_monthly: String(s.keep_monthly),
      keep_pre_upgrade: String(s.keep_pre_upgrade), encrypt: s.encrypt, alert_email: s.alert_email,
      passphrase: "", clear_passphrase: false,
    },
  });
  const enabled = watch("enabled");
  const freq = watch("frequency");
  const encrypt = watch("encrypt");
  const clear = watch("clear_passphrase");
  const submit = handleSubmit(async (v) => {
    setOk(null); setErr(null);
    const read = numberReader();
    const n = (name: "keep_last" | "keep_weekly" | "keep_monthly" | "keep_pre_upgrade", x: string) => read.get(name, x, "whole");
    const keep = {
      keep_last: n("keep_last", v.keep_last), keep_weekly: n("keep_weekly", v.keep_weekly),
      keep_monthly: n("keep_monthly", v.keep_monthly), keep_pre_upgrade: n("keep_pre_upgrade", v.keep_pre_upgrade),
    };
    if (Object.keys(read.errors).length) {
      for (const [k, message] of Object.entries(read.errors)) setError(k as keyof typeof keep, { message });
      return;
    }
    try {
      await put("api/admin/settings/backup", {
        enabled: v.enabled, frequency: v.frequency, weekday: Number(v.weekday), time: v.time, timezone: v.timezone.trim(),
        ...keep,
        encrypt: v.encrypt, alert_email: v.alert_email,
        passphrase: v.clear_passphrase ? "" : v.passphrase ? v.passphrase : null,
      });
      setValue("passphrase", ""); setValue("clear_passphrase", false);
      qc.invalidateQueries({ queryKey: ["admin", "backups"] });
      setOk("Saved.");
    } catch (e) {
      const m = applyFieldErrors(e, setError);
      if (m) setErr(m);
    }
  });
  const fe = formState.errors;
  return (
    <TitledBox title="Schedule and retention" hint="When backups run and how many are kept" icon={CalendarClock}>
      <div>
        <form onSubmit={submit} className="grid gap-4 text-sm" noValidate>
          {err && <ErrorBox error={new Error(err)} />}
          {ok && <Notice>{ok}</Notice>}
          <Checkbox label="Back up automatically" {...register("enabled")} />
          <fieldset disabled={!enabled} className="grid gap-3 disabled:opacity-60 sm:grid-cols-4">
            <Field label="How often" htmlFor="bk_freq" error={fe.frequency?.message}>
              <Select id="bk_freq" {...register("frequency")}>
                <option value="daily">Daily</option>
                <option value="weekly">Weekly</option>
              </Select>
            </Field>
            {freq === "weekly" && (
              <Field label="Day" htmlFor="bk_wd" error={fe.weekday?.message}>
                <Select id="bk_wd" {...register("weekday")}>
                  {WEEKDAYS.map((d, i) => <option key={d} value={i}>{d}</option>)}
                </Select>
              </Field>
            )}
            <Field label="Time" htmlFor="bk_time" error={fe.time?.message}>
              <Input id="bk_time" type="time" step={60} {...register("time")} />
            </Field>
            <Field label="Time zone" htmlFor="bk_tz" error={fe.timezone?.message} className={freq === "weekly" ? "" : "sm:col-span-2"}>
              <Input id="bk_tz" list="bk_tz_list" autoComplete="off" {...register("timezone")} />
              <datalist id="bk_tz_list">{timeZones.map((z) => <option key={z} value={z} />)}</datalist>
            </Field>
          </fieldset>
          <p className="text-xs text-muted-foreground">If the server is down at that time, the backup runs once when it's back. A failed run is retried every hour until the next scheduled time.</p>

          <div className="grid gap-3 border-t pt-4 sm:grid-cols-4">
            <Field label="Keep the last" htmlFor="bk_kl" hint="backups (at least 1)" error={fe.keep_last?.message}>
              <Input id="bk_kl" inputMode="numeric" {...register("keep_last")} />
            </Field>
            <Field label="Plus weekly for" htmlFor="bk_kw" hint="weeks (0 = off)" error={fe.keep_weekly?.message}>
              <Input id="bk_kw" inputMode="numeric" {...register("keep_weekly")} />
            </Field>
            <Field label="Plus monthly for" htmlFor="bk_km" hint="months (0 = off)" error={fe.keep_monthly?.message}>
              <Input id="bk_km" inputMode="numeric" {...register("keep_monthly")} />
            </Field>
            <Field label="Pre-upgrade backups" htmlFor="bk_kp" hint="keep the last N (0 = all)" error={fe.keep_pre_upgrade?.message}>
              <Input id="bk_kp" inputMode="numeric" {...register("keep_pre_upgrade")} />
            </Field>
          </div>
          <p className="text-xs text-muted-foreground">
            After each successful backup, scheduled backups are kept if they're among the last N, or the newest of one of the last weekly or monthly periods.
            Manual backups are kept until you delete them.
          </p>

          <div className="grid gap-3 border-t pt-4">
            <Checkbox label="Email admins when a scheduled backup fails or none has succeeded for two periods" {...register("alert_email")} />
            {!st.email_configured
              ? <p className="text-xs text-muted-foreground">Outgoing email isn't set up yet (Email tab), so no alerts can be sent.</p>
              : st.alert_recipients === 0 && <p className="text-xs text-muted-foreground">No admin gets these by email: it needs a verified address and Backup failures → Email on under Settings → Preferences.</p>}
          </div>

          <div className="grid gap-3 border-t pt-4">
            <Checkbox label="Encrypt backups with a passphrase (age)" {...register("encrypt")} />
            {encrypt && (
              <>
                <Notice className="border border-warning/50">
                  Backups hold every user's data, password hashes, two-factor secrets and the key for stored secrets. Encryption protects copies that leave
                  this server. The passphrase is stored (encrypted) so scheduled backups can use it, so it doesn't protect against someone who already has the data volume.
                  <span className="font-medium"> Keep the passphrase in your password manager: without it, encrypted backups can't be restored.</span>
                  {" "}Any machine can decrypt one with <code>age -d</code>.
                </Notice>
                <Field label={s.passphrase_set ? "New passphrase" : "Passphrase"} htmlFor="bk_pp_set" error={fe.passphrase?.message}
                  hint={s.passphrase_set ? "A passphrase is saved. Leave blank to keep it. Changing it doesn't re-encrypt existing backups." : "At least 15 characters."}>
                  <Input id="bk_pp_set" type="password" autoComplete="new-password" disabled={clear} {...register("passphrase")} />
                </Field>
              </>
            )}
            {!encrypt && s.passphrase_set && <Checkbox label="Remove the saved passphrase" {...register("clear_passphrase")} />}
            {!encrypt && fe.passphrase?.message && <p className="text-xs font-medium text-destructive" role="alert">{fe.passphrase.message}</p>}
          </div>
          <Button type="submit" disabled={formState.isSubmitting} className="justify-self-start">Save backup settings</Button>
        </form>
      </div>
    </TitledBox>
  );
}

type CloudState = {
  settings: {
    enabled: boolean; endpoint: string; region: string; bucket: string; prefix: string;
    keep_last: number; keep_weekly: number; keep_monthly: number;
    keys_set: boolean; passphrase_set: boolean; passphrase_confirmed: boolean;
  };
  status: {
    last_upload_at: number; last_upload_name: string; last_error_at: number; last_error: string;
    pending: string; not_deleted: number; not_deleted_why: string;
  };
  uploading: boolean;
};

const useCloud = () => useQuery({
  queryKey: ["admin", "cloud"],
  queryFn: () => get<CloudState>("api/admin/backups/remote"),
  // Uploads start on their own after a backup, so keep watching while on.
  refetchInterval: (q) => (q.state.data?.uploading ? 2000 : q.state.data?.settings.enabled ? 5000 : false),
});

type CloudForm = {
  enabled: boolean; endpoint: string; region: string; bucket: string; prefix: string;
  keep_last: string; keep_weekly: string; keep_monthly: string;
  access_key: string; secret_key: string; passphrase: string; passphrase_saved: boolean;
};

const PROVIDERS = [
  { label: "Backblaze B2", endpoint: "s3.<region>.backblazeb2.com", region: "us-west-004" },
  { label: "Wasabi", endpoint: "s3.<region>.wasabisys.com", region: "us-east-1" },
  { label: "AWS S3", endpoint: "s3.<region>.amazonaws.com", region: "us-east-1" },
];

function CloudBackupCard() {
  const q = useCloud();
  if (q.isLoading) return <Loading />;
  if (loadError(q)) return <ErrorBox error={loadError(q)} />;
  return <CloudSettings st={q.data!} />;
}

function CloudSettings({ st }: { st: CloudState }) {
  const qc = useQueryClient();
  const s = st.settings;
  const [ok, setOk] = React.useState<string | null>(null);
  const [err, setErr] = React.useState<string | null>(null);
  const [testing, setTesting] = React.useState(false);
  const { register, handleSubmit, formState, watch, getValues, reset, setError, clearErrors } = useForm<CloudForm>({
    defaultValues: {
      enabled: s.enabled, endpoint: s.endpoint, region: s.region, bucket: s.bucket, prefix: s.prefix,
      keep_last: String(s.keep_last), keep_weekly: String(s.keep_weekly), keep_monthly: String(s.keep_monthly),
      access_key: "", secret_key: "", passphrase: "", passphrase_saved: false,
    },
  });
  const enabled = watch("enabled");
  const newPassphrase = watch("passphrase");
  const needConfirm = enabled && (!!newPassphrase || !s.passphrase_confirmed);
  // Null when a box can't be read; the box is marked and nothing is sent.
  const body = (v: CloudForm) => {
    const read = numberReader();
    const n = (name: "keep_last" | "keep_weekly" | "keep_monthly", x: string) => read.get(name, x, "whole") ?? -1;
    const out = { ...v, keep_last: n("keep_last", v.keep_last), keep_weekly: n("keep_weekly", v.keep_weekly), keep_monthly: n("keep_monthly", v.keep_monthly) };
    for (const [k, message] of Object.entries(read.errors)) setError(k as "keep_last", { message });
    return Object.keys(read.errors).length ? null : out;
  };
  const fail = (e: unknown) => {
    const m = applyFieldErrors(e, setError);
    if (m) setErr(m);
  };
  const submit = handleSubmit(async (v) => {
    setOk(null); setErr(null);
    const out = body(v);
    if (!out) return;
    try {
      await put("api/admin/settings/backup-remote", out);
      // What was just saved is the new starting point, so nothing counts as unsaved.
      reset({ ...v, access_key: "", secret_key: "", passphrase: "", passphrase_saved: false });
      setOpen(true);
      qc.invalidateQueries({ queryKey: ["admin", "cloud"] });
      qc.invalidateQueries({ queryKey: ["admin", "backups"] });
      setOk("Saved.");
    } catch (e) { fail(e); }
  });
  const test = async () => {
    setOk(null); setErr(null); clearErrors();
    const out = body(getValues());
    if (!out) return;
    setTesting(true);
    try {
      const r = await post<{ delete_refused: boolean }>("api/admin/backups/remote/test", out);
      setOk(r.delete_refused
        ? "Connected: upload, download and list work. The storage refused to delete the test file, so old copies will stay until the bucket's own rules remove them."
        : "Connected: upload, download, list and delete all work.");
    } catch (e) { fail(e); }
    finally { setTesting(false); }
  };
  const fe = formState.errors;
  const x = st.status;
  // Settings start hidden once set up. Until the admin chooses, they're open if
  // there are no keys yet or the passphrase still needs confirming. Unsaved
  // edits and field errors keep them open.
  const [open, setOpen] = React.useState<boolean | null>(null);
  const mustShow = formState.isDirty || Object.keys(fe).length > 0;
  const shown = mustShow || (open ?? (!s.keys_set || (s.enabled && !s.passphrase_confirmed)));
  return (
    <TitledBox title="Cloud copies" hint="A second copy in case this server is lost" icon={CloudUpload}>
      <div className="grid gap-4 text-sm">
        <p className="text-muted-foreground">
          Copy each backup to S3-compatible storage (Backblaze B2, Wasabi, AWS S3) after it passes its check, so losing this server doesn't lose the backups.
          Cloud copies are always encrypted. A failed upload is retried every hour and, if the failure emails under Schedule and retention are on, sent to admins.
        </p>
        {s.enabled && (
          <dl className="grid gap-x-6 gap-y-2 sm:grid-cols-2">
            <div><dt className="text-muted-foreground">Last upload</dt><dd>{x.last_upload_at ? dateTime(x.last_upload_at) : "Never"}</dd></div>
            <div><dt className="text-muted-foreground">Now</dt><dd>{st.uploading ? "Uploading…" : x.pending ? "Waiting to retry" : "Idle"}</dd></div>
          </dl>
        )}
        {s.enabled && !s.passphrase_confirmed && (
          <Notice className="border border-warning/50">
            The backup passphrase changed, so uploads are stopped. Save it outside this server, tick the box in the settings below and save.
          </Notice>
        )}
        {x.last_error && (
          <div role="alert" className="flex items-start gap-2 rounded-md border border-destructive/40 bg-destructive/10 p-3 text-destructive">
            <AlertTriangle className="mt-0.5 size-4 shrink-0" />
            <span>Last upload failed {dateTime(x.last_error_at)}: {x.last_error}</span>
          </div>
        )}
        {x.not_deleted_why && (
          <Notice className="border border-warning/50">
            {x.not_deleted > 0 ? `${x.not_deleted} old cloud copies couldn't be deleted` : "Old cloud copies couldn't be cleared"}: {x.not_deleted_why}.
            With Object Lock this is expected; a lifecycle rule on the bucket can remove them once the lock ends.
          </Notice>
        )}
        {!s.enabled && s.keys_set && <p className="text-muted-foreground">Copying to cloud storage is turned off.</p>}
        {s.keys_set && <CloudCopies uploadedAt={x.last_upload_at} />}
        <div className="flex flex-wrap items-center justify-between gap-2 border-t pt-4">
          <h3 className="font-medium">Connection settings</h3>
          <Button type="button" variant="outline" size="sm" aria-expanded={shown} aria-controls="cl_settings"
            disabled={mustShow} title={mustShow ? "Save your changes first" : undefined} onClick={() => setOpen(!shown)}>
            {shown ? "Hide settings" : "Show settings"}
          </Button>
        </div>
        {/* Hidden, not removed, so what was typed is kept. */}
        <form id="cl_settings" hidden={!shown} onSubmit={submit} className="grid gap-4" noValidate>
          {err && <ErrorBox error={new Error(err)} />}
          {ok && <Notice>{ok}</Notice>}
          <Checkbox label="Copy backups to cloud storage" {...register("enabled")} />
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label="Endpoint" htmlFor="cl_ep" error={fe.endpoint?.message}
              hint={PROVIDERS.map((p) => `${p.label}: ${p.endpoint}`).join(", ")}>
              <Input id="cl_ep" autoComplete="off" spellCheck={false} placeholder="s3.us-west-004.backblazeb2.com" {...register("endpoint")} />
            </Field>
            <Field label="Region" htmlFor="cl_region" error={fe.region?.message}>
              <Input id="cl_region" autoComplete="off" spellCheck={false} placeholder="us-west-004" {...register("region")} />
            </Field>
            <Field label="Bucket" htmlFor="cl_bucket" error={fe.bucket?.message}>
              <Input id="cl_bucket" autoComplete="off" spellCheck={false} {...register("bucket")} />
            </Field>
            <Field label="Folder in the bucket (optional)" htmlFor="cl_prefix" error={fe.prefix?.message}
              hint="Give each server its own folder, or their retention will delete each other's copies.">
              <Input id="cl_prefix" autoComplete="off" spellCheck={false} placeholder="vet/" {...register("prefix")} />
            </Field>
            <Field label="Access key ID" htmlFor="cl_ak" error={fe.access_key?.message}
              hint={s.keys_set ? "Keys are saved. Leave blank to keep them." : "Use a key limited to this one bucket."}>
              <Input id="cl_ak" autoComplete="off" spellCheck={false} {...register("access_key")} />
            </Field>
            <Field label="Secret access key" htmlFor="cl_sk" error={fe.secret_key?.message}>
              <Input id="cl_sk" type="password" autoComplete="new-password" {...register("secret_key")} />
            </Field>
          </div>

          <div className="grid gap-3 border-t pt-4 sm:grid-cols-3">
            <Field label="Keep the last" htmlFor="cl_kl" hint="cloud copies" error={fe.keep_last?.message}>
              <Input id="cl_kl" inputMode="numeric" {...register("keep_last")} />
            </Field>
            <Field label="Plus weekly for" htmlFor="cl_kw" hint="weeks (0 = off)" error={fe.keep_weekly?.message}>
              <Input id="cl_kw" inputMode="numeric" {...register("keep_weekly")} />
            </Field>
            <Field label="Plus monthly for" htmlFor="cl_km" hint="months (0 = off)" error={fe.keep_monthly?.message}>
              <Input id="cl_km" inputMode="numeric" {...register("keep_monthly")} />
            </Field>
          </div>

          <div className="grid gap-3 border-t pt-4">
            <Field label={s.passphrase_set ? "New encryption passphrase (optional)" : "Encryption passphrase"} htmlFor="cl_pp" error={fe.passphrase?.message}
              hint={s.passphrase_set ? "Leave blank to keep the saved one. It is shared with encrypted local backups." : "At least 15 characters. It is also used for encrypted local backups."}>
              <Input id="cl_pp" type="password" autoComplete="new-password" {...register("passphrase")} />
            </Field>
            {needConfirm && (
              <div className="grid gap-1">
                <Checkbox label="I saved this passphrase somewhere other than this server, such as my password manager" {...register("passphrase_saved")} />
                <p className="text-xs text-muted-foreground">If this server is lost and you don't have the passphrase, the cloud copies can't be opened by anyone.</p>
                {fe.passphrase_saved?.message && <p className="text-xs font-medium text-destructive" role="alert">{fe.passphrase_saved.message}</p>}
              </div>
            )}
          </div>
          <div className="flex flex-wrap gap-2">
            <Button type="submit" disabled={formState.isSubmitting}>Save cloud settings</Button>
            <Button type="button" variant="outline" onClick={test} disabled={testing}>
              {testing && <Loader2 className="animate-spin" />} Test connection
            </Button>
          </div>
        </form>
      </div>
    </TitledBox>
  );
}

function CloudCopies({ uploadedAt }: { uploadedAt: number }) {
  const confirm = useConfirm();
  const [open, setOpen] = React.useState(false);
  const [err, setErr] = React.useState<unknown>(null);
  const [msg, setMsg] = React.useState<string | null>(null);
  const [busy, setBusy] = React.useState<string | null>(null);
  const [ask, setAsk] = React.useState<BackupEntry | null>(null);
  const q = useQuery({ queryKey: ["admin", "cloud", "copies", uploadedAt], queryFn: () => get<BackupEntry[]>("api/admin/backups/remote/copies"), enabled: open, retry: false });

  const restore = async (e: BackupEntry, passphrase = "", confirmed = false) => {
    if (!confirmed && !confirm(`Restore ${e.name} from cloud storage? ALL current data (every user, vehicle, record and photo) will be replaced. Everyone is signed out and remembered devices are forgotten. Passwords and accounts go back to how they were in the backup. The current data is kept in a pre-restore folder inside /data.`)) return;
    setErr(null); setBusy(e.name); setMsg("Downloading and verifying…");
    try {
      const r = await post<{ message: string }>(`api/admin/backups/remote/copies/${encodeURIComponent(e.name)}/restore`, { passphrase });
      setAsk(null); setMsg(r.message);
      window.setTimeout(() => { window.location.href = new URL("login", document.baseURI).toString(); }, 8000);
    } catch (ex) {
      setMsg(null); setBusy(null);
      if (ex instanceof ApiError && ex.fields.passphrase) setAsk(e);
      else setErr(ex);
    }
  };

  return (
    <div className="grid gap-3 border-t pt-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-medium">Copies in the bucket</h3>
        <Button variant="outline" size="sm" onClick={() => (open ? void q.refetch() : setOpen(true))}>{open ? "Refresh" : "Show copies"}</Button>
      </div>
      <ErrorBox error={err ?? q.error} />
      {msg && <Notice>{msg}</Notice>}
      {open && q.isFetching && <Loading />}
      {open && q.data && !q.isFetching && (q.data.length === 0 ? (
        <p className="text-muted-foreground">No backups in the bucket yet.</p>
      ) : (
        <ul className="max-h-96 divide-y overflow-y-auto">
          {q.data.map((e) => (
            <li key={e.name} className="flex flex-wrap items-center justify-between gap-2 py-2">
              <div className="grid min-w-0 gap-1">
                <span className="font-medium" title={e.name}>{dateTime(e.created_at_unix)}</span>
                <span className="flex flex-wrap items-center gap-1 text-xs text-muted-foreground">
                  {kindBadge(e.kind)} <span className="ml-1">{bytes(e.size)}</span>
                </span>
              </div>
              <Button size="icon" variant="ghost" title="Restore from the bucket" aria-label={`Restore ${e.name} from the bucket`} disabled={busy !== null} onClick={() => restore(e)}><RotateCcw /></Button>
            </li>
          ))}
        </ul>
      ))}
      {ask && <PassphraseDialog name={ask.name} action="restore" onClose={() => setAsk(null)} onSubmit={(p) => restore(ask, p, true)} />}
    </div>
  );
}

function OnDemandBackupCards() {
  const fileRef = React.useRef<HTMLInputElement>(null);
  const confirm = useConfirm();
  const [status, setStatus] = React.useState<string | null>(null);
  const [err, setErr] = React.useState<unknown>(null);
  const [busy, setBusy] = React.useState(false);

  // The download is a plain link (streamed by the browser), so confirm the
  // password first if needed, then start it.
  const [dlErr, setDlErr] = React.useState<unknown>(null);
  const download = async () => {
    setDlErr(null);
    try {
      if (!(await ensureStepUp())) return;
      const a = document.createElement("a");
      a.href = apiUrl("api/admin/backup");
      a.download = "";
      document.body.appendChild(a);
      a.click();
      a.remove();
    } catch (e) { setDlErr(e); }
  };

  const restore = async (f: File | undefined) => {
    if (!f) return;
    if (!confirm(`Restore from ${f.name}? ALL current data (every user, vehicle, record and photo) will be replaced. Everyone is signed out and remembered devices are forgotten. Passwords and accounts go back to how they were in the backup. The current data is kept in a pre-restore folder inside /data.`)) {
      if (fileRef.current) fileRef.current.value = "";
      return;
    }
    setErr(null);
    // Confirm before the (possibly large) upload rather than after it.
    try {
      if (!(await ensureStepUp())) { if (fileRef.current) fileRef.current.value = ""; return; }
    } catch (e) { setErr(e); return; }
    setBusy(true); setStatus("Uploading and verifying backup…");
    try {
      const r = await api<{ message: string }>("api/admin/restore", {
        method: "POST", raw: f, contentType: f.name.endsWith(".age") ? "application/octet-stream" : "application/gzip",
      });
      setStatus(r.message);
      // The server restarts to apply the backup; send the user to sign in again.
      window.setTimeout(() => { window.location.href = new URL("login", document.baseURI).toString(); }, 8000);
    } catch (e) {
      setErr(e); setStatus(null); setBusy(false);
    } finally {
      if (fileRef.current) fileRef.current.value = "";
    }
  };

  return (
    <>
      <TitledBox title="Download a fresh backup" hint="One file with everything, straight to your device" icon={Download}>
        <div className="grid gap-3 text-sm">
          <p className="text-muted-foreground">
            Makes a backup on the fly and downloads it without saving it on the server: one <code>.tar.gz</code> file with the database (all users),
            uploaded photos and receipts, remembered stations and grades, settings, and the encryption key for stored secrets.
          </p>
          <Notice className="border border-warning/50">
            Treat backups like a password vault: they contain every user's data and the key that decrypts SMTP and two-factor secrets.
            Store them encrypted.
          </Notice>
          <ErrorBox error={dlErr} />
          <Button className="justify-self-start" onClick={download}><Download /> Download backup</Button>
        </div>
      </TitledBox>
      <TitledBox title="Restore from a file" hint="Put a backup back in place of the current data" icon={History}>
        <div className="grid gap-3 text-sm">
          <p className="text-muted-foreground">
            Upload a backup made by this app (<code>.tar.gz</code>, or <code>.tar.gz.age</code> if encrypted). It's checked first (file list, database integrity);
            if it passes, the app restarts and applies it. Make sure the container restart policy is <code>unless-stopped</code> or <code>always</code>.
          </p>
          <p className="text-xs text-muted-foreground">
            An encrypted file is opened with the passphrase saved in the backup settings above. If it was made with a different passphrase, save that one first
            (or decrypt the file with <code>age -d</code> and upload the <code>.tar.gz</code>).
          </p>
          <ErrorBox error={err} />
          {status && <Notice>{status}</Notice>}
          <input ref={fileRef} type="file" accept=".tar.gz,.tgz,.age,application/gzip" className="hidden" onChange={(e) => restore(e.target.files?.[0])} />
          <Button variant="destructive" className="justify-self-start" disabled={busy} onClick={() => fileRef.current?.click()}><Upload /> Restore from file…</Button>
        </div>
      </TitledBox>
    </>
  );
}
