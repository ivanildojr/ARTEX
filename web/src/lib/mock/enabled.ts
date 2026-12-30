// Mock switch. Public variable injected at build time (readable in the browser only with the NEXT_PUBLIC_ prefix).
// Vercel set NEXT_PUBLIC_MOCK=1 and the whole site uses mocks with no backend.
export const MOCK = process.env.NEXT_PUBLIC_MOCK === "1";
