import path from "node:path";
import type { NextConfig } from "next";

const isDevelopment = process.env.NODE_ENV === "development";
const contentSecurityPolicy = [
  "default-src 'self'",
  `script-src 'self' 'unsafe-inline'${isDevelopment ? " 'unsafe-eval'" : ""}`,
  "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data: blob:",
  "media-src 'self' blob:",
  "frame-src 'self' blob: https://www.youtube-nocookie.com https://player.vimeo.com https://www.figma.com",
  "font-src 'self' data:",
  `connect-src 'self'${isDevelopment ? " ws: wss:" : ""}`,
  "worker-src 'self' blob:",
  "object-src 'none'",
  "base-uri 'self'",
  "form-action 'self'",
  "frame-ancestors 'none'",
].join("; ");

const securityHeaders = [
  { key: "Content-Security-Policy", value: contentSecurityPolicy },
  { key: "X-Content-Type-Options", value: "nosniff" },
  { key: "X-Frame-Options", value: "DENY" },
  { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
  {
    key: "Permissions-Policy",
    value: "camera=(), microphone=(), geolocation=(), payment=(), usb=()",
  },
];

const nextConfig: NextConfig = {
  output: "standalone",
  poweredByHeader: false,
  allowedDevOrigins: isDevelopment ? ["127.0.0.1"] : undefined,
  experimental: isDevelopment ? { proxyClientMaxBodySize: "301mb" } : undefined,
  turbopack: {
    // 生成客户端位于仓库根的 contracts/generated/typescript（app 根之外）。
    // Turbopack 默认不解析项目根以外的文件，需把 root 提升到仓库根（monorepo 布局）。
    root: path.join(__dirname, "../.."),
  },
  async headers() {
    return [{ source: "/:path*", headers: securityHeaders }];
  },
  async rewrites() {
    // Production Nginx sends API, OAuth and health requests directly to Go.
    if (!isDevelopment) return [];
    const apiBaseUrl = process.env.API_BASE_URL ?? "http://localhost:8080";
    return [
      {
        source: "/healthz",
        destination: `${apiBaseUrl}/healthz`,
      },
      {
        source: "/readyz",
        destination: `${apiBaseUrl}/readyz`,
      },
      {
        source: "/.well-known/oauth-authorization-server",
        destination: `${apiBaseUrl}/.well-known/oauth-authorization-server`,
      },
      {
        source: "/.well-known/jwks.json",
        destination: `${apiBaseUrl}/.well-known/jwks.json`,
      },
      {
        source: "/oauth/token",
        destination: `${apiBaseUrl}/oauth/token`,
      },
      {
        source: "/oauth/revoke",
        destination: `${apiBaseUrl}/oauth/revoke`,
      },
      {
        source: "/oauth/introspect",
        destination: `${apiBaseUrl}/oauth/introspect`,
      },
      {
        source: "/api/:path*",
        destination: `${apiBaseUrl}/api/:path*`,
      },
    ];
  },
};

export default nextConfig;
