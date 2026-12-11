"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";

export default function ContextRedirectPage() {
  const router = useRouter();
  useEffect(() => {
    router.replace("/dashboard/compression");
  }, [router]);
  return null;
}
