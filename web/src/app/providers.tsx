"use client";

import React, { useMemo, useState } from "react";
import { useRouter } from "next/navigation";
import { QueryClientProvider } from "@tanstack/react-query";
import { ApiClientProvider, createApiClient } from "@/lib/api/client";
import { createAppQueryClient } from "@/lib/query/options";
import { useRegistrationUIStore } from "@/stores/registration-ui-store";

export function Providers({ children }: { children: React.ReactNode }): React.JSX.Element {
  const router = useRouter();
  const [queryClient] = useState(() => createAppQueryClient());

  const apiClient = useMemo(
    () =>
      createApiClient({
        onUnauthorized: () => {
          queryClient.clear();
          useRegistrationUIStore.getState().reset();
          router.replace("/login");
          router.refresh();
        },
      }),
    [queryClient, router],
  );

  return (
    <ApiClientProvider client={apiClient}>
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    </ApiClientProvider>
  );
}
