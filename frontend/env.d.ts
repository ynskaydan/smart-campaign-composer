/// <reference types="vite/client" />

interface ImportMetaEnv {
  // Default API token for local development (D-12). A saved token wins.
  readonly VITE_APP_TOKEN?: string
}
