# Gmail in the Bot computer's browser

Searches open by URL: https://mail.google.com/mail/u/0/#search/<query>. Gmail operators narrow a search: from:, subject:, newer_than:7d, is:unread and category:promotions are among them.

Read the result list with browser_snapshot and open a message with browser_click on its subject ref, then read it in full once (classic fallback: browser.read / browser.click by visible text).

Label each click with its real effect. Opening and reading a mail has none.

When the browser cannot open the mailbox, the answer names what was tried and what stopped it, and that a mail connection is added or reconnected in Settings > Connections.
