import { Suspense } from "react";
import { OAuthAuthorizeView } from "@/components/auth/oauth-authorize-view";

export default function OAuthAuthorizePage() {
  return (
    <Suspense
      fallback={
        <div className="mx-auto max-w-lg px-5 py-16 text-center text-sm text-muted-foreground">
          正在加载 OAuth 2.0 授权确认…
        </div>
      }
    >
      <OAuthAuthorizeView />
    </Suspense>
  );
}
