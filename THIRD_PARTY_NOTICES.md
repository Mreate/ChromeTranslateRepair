# Third-party notices

This repository does not bundle source code from other browser-translation projects.

All files under `internal/assets/` are original project code and do not contain
third-party JavaScript source.

The Go standard library is used under its BSD-style license; see `LICENSE-GO`.
The main project is licensed under MIT; see `LICENSE`.

The installer is built with Inno Setup (https://jrsoftware.org/), Copyright (C)
1997-2025 Jordan Russell and contributors. Inno Setup is a build-time tool; its
license is included in [`installer/INNO_SETUP_LICENSE.txt`](installer/INNO_SETUP_LICENSE.txt).
The generated installer retains Inno Setup's About box and notice links.
The Simplified Chinese installer translation in
[`installer/Languages/ChineseSimplified.isl`](installer/Languages/ChineseSimplified.isl)
is a user-contributed Inno Setup translation; its maintainer and attribution
are recorded in the file header.

The desktop shell uses .NET 8 WinForms and the Microsoft WebView2 SDK. The WebView2
Runtime is installed separately on the user's machine; the application embeds it in
its own window and does not launch the Edge or Chrome browser executable. The SDK's
redistribution terms and third-party notices are included in
[`third_party_licenses/WebView2-LICENSE.txt`](third_party_licenses/WebView2-LICENSE.txt)
and [`third_party_licenses/WebView2-NOTICE.txt`](third_party_licenses/WebView2-NOTICE.txt),
and are copied into release packages.

The Microsoft Edge `translatetext` endpoint is an unofficial browser endpoint. This
project is not affiliated with, endorsed by, or sponsored by Microsoft or Google.
