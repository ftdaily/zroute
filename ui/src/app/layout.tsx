import type { Metadata } from "next";
import "./globals.css";
import { ThemeProvider } from "@/components/ThemeProvider";

export const metadata: Metadata = {
  title: "ZRoute Dashboard",
  description: "ZRoute local gateway control plane and observability dashboard",
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en" data-theme="dark" data-ci-appearance="editions" className="dark">
      <body className="ci-theme antialiased">
        <ThemeProvider>{children}</ThemeProvider>
      </body>
    </html>
  );
}
