export const PERMISSION_MODES = [
  {
    value: "bypassPermissions",
    label: "Autônomo (sem pedir aprovação)",
    short: "Autônomo",
  },
  {
    value: "acceptEdits",
    label: "Aceita edições, pede para comandos",
    short: "Aceita edições",
  },
  {
    value: "auto",
    label: "Automático (classificador decide)",
    short: "Automático",
  },
] as const
