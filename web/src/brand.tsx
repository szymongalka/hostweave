// SPDX-License-Identifier: AGPL-3.0-or-later

// The only place where the panel gets its name and logo.
import mark from "../../logo.svg?raw";

export const brand = { name: "Hostweave", command: "hostweave" };

export const Mark = () => <span className="brand-mark" aria-hidden="true" dangerouslySetInnerHTML={{ __html: mark }} />;
