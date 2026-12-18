import type { Metadata } from "next";
import "./globals.css";
import { LocaleProvider } from "@/lib/i18n";
import { Providers } from "./providers";

export const metadata: Metadata = {
  title: "Hệ thống Đăng ký Học phần",
  description: "Cổng đăng ký học phần trực tuyến dành cho sinh viên",
};

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>): React.JSX.Element {
  return (
    <html lang="vi">
      <body className="min-h-screen antialiased">
        <LocaleProvider>
          <Providers>{children}</Providers>
        </LocaleProvider>
      </body>
    </html>
  );
}
