// SPDX-License-Identifier: AGPL-3.0-or-later

import forge from "node-forge/lib/forge";
import "node-forge/lib/pkcs12";
import "node-forge/lib/x509";

const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";

// Same rules as in internal/cert. RSA, because forge cannot save other keys, and the browser alone cannot write PKCS #12.
export async function newCert(name: string) {
  const algorithm = { name: "RSASSA-PKCS1-v1_5", modulusLength: 3072, publicExponent: new Uint8Array([1, 0, 1]), hash: "SHA-256" };
  const pair = await crypto.subtle.generateKey(algorithm, true, ["sign", "verify"]);
  const pkcs8 = new Uint8Array(await crypto.subtle.exportKey("pkcs8", pair.privateKey));
  const key = forge.pki.privateKeyFromAsn1(forge.asn1.fromDer(forge.util.createBuffer(pkcs8))) as forge.pki.rsa.PrivateKey;

  const cert = forge.pki.createCertificate();
  cert.publicKey = forge.pki.setRsaPublicKey(key.n, key.e);
  const serial = crypto.getRandomValues(new Uint8Array(16));
  serial[0] = (serial[0] & 0x3f) | 0x40; // positive and without leading zeros
  cert.serialNumber = Array.from(serial, (b) => b.toString(16).padStart(2, "0")).join("");
  cert.validity.notBefore = new Date(Date.now() - 3_600_000);
  cert.validity.notAfter = new Date();
  cert.validity.notAfter.setFullYear(cert.validity.notAfter.getFullYear() + 2);
  const subject = [{ name: "commonName", value: `Hostweave ${name}` }];
  cert.setSubject(subject);
  cert.setIssuer(subject);
  cert.setExtensions([
    { name: "basicConstraints", cA: false, critical: true },
    { name: "keyUsage", digitalSignature: true, critical: true },
    { name: "extKeyUsage", clientAuth: true },
  ]);
  cert.sign(key, forge.md.sha256.create());

  const password = Array.from(crypto.getRandomValues(new Uint8Array(26)), (b) => alphabet[b & 31]).join("");
  // macOS refuses files with newer encryption. It is the random password that keeps the key safe.
  const p12 = forge.pkcs12.toPkcs12Asn1(key, [cert], password, { algorithm: "3des", friendlyName: `Hostweave ${name}` });
  const der = forge.asn1.toDer(forge.pki.certificateToAsn1(cert)).getBytes();
  return {
    data: forge.util.encode64(der),
    fingerprint: forge.md.sha256.create().update(der).digest().toHex(),
    file: Uint8Array.from(forge.asn1.toDer(p12).getBytes(), (c) => c.charCodeAt(0)),
    password,
  };
}
