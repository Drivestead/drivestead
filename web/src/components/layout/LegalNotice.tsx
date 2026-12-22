import { useAuthConfig, useMe } from "@/features/auth/auth";
import { APP_NAME } from "@/lib/brand";
import { cn } from "@/lib/utils";

// The notice AGPL-3.0 asks an interactive program to show, with the offer of
// source. Signed-out visitors get the link without the version number.
export function LegalNotice({ className }: { className?: string }) {
  const source = useAuthConfig().data?.source_url;
  const version = useMe().data?.version;
  if (!source) return null;
  const release = version && /^\d+\.\d+\.\d+/.test(version);
  const link = "underline underline-offset-4 hover:text-foreground";
  return (
    <p className={cn("text-xs text-muted-foreground", className)}>
      © 2026 {APP_NAME}. {version ? `Version ${version}. ` : ""}Free software under{" "}
      <a className={link} href="https://www.gnu.org/licenses/agpl-3.0.html" target="_blank" rel="noreferrer">AGPL-3.0</a>, with no warranty.{" "}
      <a className={link} href={release ? `${source}/tree/v${version}` : source} target="_blank" rel="noreferrer">Source code</a>
    </p>
  );
}
