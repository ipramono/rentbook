// Static export embedded in the Go binary (SPEC.md §17.2). Pages Router keeps
// pages free of inline scripts so the CSP can stay script-src 'self'.
/** @type {import('next').NextConfig} */
const config = {
  output: "export",
  trailingSlash: true,
  images: { unoptimized: true },
  poweredByHeader: false,
  reactStrictMode: true,
};
export default config;
