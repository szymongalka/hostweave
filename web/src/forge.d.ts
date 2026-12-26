// SPDX-License-Identifier: AGPL-3.0-or-later

// Only the needed parts of forge are loaded; the types cover the whole package.
declare module "node-forge/lib/forge" {
  import forge from "node-forge";
  export default forge;
}
declare module "node-forge/lib/pkcs12";
declare module "node-forge/lib/x509";
