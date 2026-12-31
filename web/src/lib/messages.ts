/**
 * The server's messages are short and lowercase, for scripts too. This turns
 * them into sentences that say what to do.
 */
const WHOLE: Record<string, string> = {
  required: "Fill this in",
  "out of range": "This number is too large or too small",
  "use yyyy-mm-dd": "Pick a date",
  "contains invalid characters": "This has characters that can't be saved. Type it again",
  "numbers must be positive": "Enter a number above zero",
  "not found": "This is gone, or you no longer have access to it",
  "not signed in": "You are signed out. Sign in again",
  "internal error": "Something went wrong on the server. Try again, and check the server log if it keeps happening",
  "value out of range": "One of the numbers is too large or too small",
  "validation failed": "Something in the form needs changing",
  "admin only": "Only an admin can do this",
  "this api key is read-only": "This API key can only read",
  "csrf check failed; reload the page and try again": "This page is out of date. Reload it and try again",
  "a record with these values already exists": "There is already one like this",
  "record is referenced by or refers to missing data": "Something this belongs to was deleted. Reload the page",
};

export function sentence(message: string): string {
  const m = message.trim();
  const whole = WHOLE[m.toLowerCase()];
  if (whole) return whole;
  if (/^must\b/.test(m)) return `This ${m}`;
  if (/^is\b/.test(m)) return `This ${m}`;
  if (/^at (most|least) \d+ characters?$/.test(m)) return `Use ${m}`;
  // Names such as gal_us or api.example.com keep their case.
  if (!/^[a-z][a-z'’-]*(?=[\s,;:]|\.(\s|$)|$)/.test(m)) return m;
  return m[0].toUpperCase() + m.slice(1);
}
