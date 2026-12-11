"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";

export default function LimitsRedirectPage() {
  const router = useRouter();
  useEffect(() => {
    router.replace("/dashboard/quota");
  }, [router]);
  return null;
}
