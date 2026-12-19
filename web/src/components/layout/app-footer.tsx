"use client";

import React from "react";
import { useTranslation } from "@/lib/i18n";

export function AppFooter(): React.JSX.Element {
  const { t } = useTranslation();

  return (
    <footer className="mt-auto bg-[#032b91] text-white">
      <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-2 px-4 py-4 text-xs text-blue-100 sm:px-6">
        <span className="font-semibold text-white">{t("common.institution")}</span>
        <span>{t("common.footerNote")}</span>
      </div>
    </footer>
  );
}
