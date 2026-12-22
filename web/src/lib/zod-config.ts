// Zod probes for eval support by calling `new Function("")`. Our CSP has no
// 'unsafe-eval', so the probe fails safely, but the browser still fires a CSP
// violation report on every page load. `jitless` skips the probe; validation
// results are the same.
//
// This must run before any schema is built, so main.tsx imports it first.
import { z } from "zod";

z.config({ jitless: true });
