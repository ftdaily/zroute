"use client";

import React, { createContext, useContext, useEffect, useState } from "react";

type ThemeMode = "dark" | "light";
type PaletteMode = "editions" | "classic";

interface ThemeCtx {
  theme: ThemeMode;
  palette: PaletteMode;
  setTheme: (t: ThemeMode) => void;
  setPalette: (p: PaletteMode) => void;
}

const Ctx = createContext<ThemeCtx>({
  theme: "dark",
  palette: "editions",
  setTheme: () => {},
  setPalette: () => {},
});

export function ThemeProvider({ children }: { children: React.ReactNode }) {
  const [theme, setThemeState] = useState<ThemeMode>("dark");
  const [palette, setPaletteState] = useState<PaletteMode>("editions");

  useEffect(() => {
    const savedTheme = (localStorage.getItem("zroute-theme") as ThemeMode) || "dark";
    const savedPalette = (localStorage.getItem("zroute-palette") as PaletteMode) || "editions";
    setThemeState(savedTheme);
    setPaletteState(savedPalette);
  }, []);

  useEffect(() => {
    const root = document.documentElement;
    root.setAttribute("data-theme", theme);
    if (theme === "dark") root.classList.add("dark");
    else root.classList.remove("dark");
    root.setAttribute("data-ci-appearance", palette);
    localStorage.setItem("zroute-theme", theme);
    localStorage.setItem("zroute-palette", palette);
  }, [theme, palette]);

  return (
    <Ctx.Provider
      value={{
        theme,
        palette,
        setTheme: setThemeState,
        setPalette: setPaletteState,
      }}
    >
      {children}
    </Ctx.Provider>
  );
}

export function useTheme() {
  return useContext(Ctx);
}
