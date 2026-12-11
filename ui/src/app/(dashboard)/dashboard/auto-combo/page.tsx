"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";

export default function AutoComboRedirectPage() {
  const router = useRouter();
  useEffect(() => {
    router.replace("/dashboard/combos");
  }, [router]);
  return null;
}
