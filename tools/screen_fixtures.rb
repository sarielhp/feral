#!/usr/bin/env ruby
# frozen_string_literal: true

# Builds the synthetic screen-review fixtures in testdata/screens (read by
# tui/tui_screens_test.go): every address on a reserved example domain, every
# name invented. Run it again after changing a fixture: ruby tools/screen_fixtures.rb
Dir.chdir(File.expand_path("../testdata/screens", __dir__))

def msg(name, headers, body)
  hdr = { "Date" => "Tue, 24 Nov 2026 09:00:00 +0000", "MIME-Version" => "1.0",
          "Message-ID" => "<#{name}@screens.example>" }.merge(headers)
  text = hdr.map { |k, v| "#{k}: #{v}" }.join("\r\n") + "\r\n\r\n" + body.gsub(/\r?\n/, "\r\n")
  File.binwrite("#{name}.eml", text)
end
people = (1..40).map { |i| "Person Number#{format('%02d', i)} <person#{format('%02d', i)}@corp.example>" }
msg("01-many-recipients", { "From" => "Dana Organiser <dana@corp.example>", "To" => people[0, 12].join(", "),
  "Cc" => people[12, 28].join(", "), "Subject" => "All-hands logistics", "Content-Type" => "text/plain; charset=utf-8" },
  "Everyone is invited.\n")
msg("02-hebrew-mixed", { "From" => "=?utf-8?b?#{['רונית כהן'].pack('m0')}?= <ronit@example.org>", "To" => "Ann <ann@example.com>",
  "Subject" => "=?utf-8?b?#{['פגישה ב-10:30 about the Q3 report (גרסה 2)'].pack('m0')}?=", "Content-Type" => "text/plain; charset=utf-8" },
  "שלום,\nהדו\"ח של Q3 מצורף, version 2.1 — ראו סעיף 4.\nThanks, רונית\n")
msg("03-long-subject", { "From" => "Notifications <noreply@service.example>", "To" => "ann@example.com",
  "Subject" => "Re: Re: Fwd: RE: " + "very long subject that keeps going " * 9, "Content-Type" => "text/plain; charset=utf-8" },
  "See subject.\n")
msg("04-long-url", { "From" => "Tracker <t@links.example>", "To" => "ann@example.com", "Subject" => "Your link",
  "Content-Type" => "text/plain; charset=utf-8" },
  "Click: https://links.example/track?u=" + "a1b2c3d4" * 40 + "&x=1\nand a word" + "x" * 150 + "end\n")
msg("05-wide-chars", { "From" => "=?utf-8?b?#{['山田 太郎 🍣'].pack('m0')}?= <taro@tokyo.example>", "To" => "ann@example.com",
  "Subject" => "=?utf-8?b?#{['会議の議事録 📎 全角テキストの折り返しテスト'].pack('m0')}?=", "Content-Type" => "text/plain; charset=utf-8" },
  "日本語の本文です。" * 20 + "\n😀 emoji line 👍🏽 family 👨‍👩‍👧\n")
msg("06-no-from-no-subject", { "To" => "ann@example.com", "Content-Type" => "text/plain; charset=utf-8" }, "orphan\n")
msg("07-deep-quotes", { "From" => "Bob <bob@example.org>", "To" => "Ann <ann@example.com>", "Subject" => "Re: plan",
  "Content-Type" => "text/plain; charset=utf-8" },
  "Sounds good.\n\nOn Mon, Ann wrote:\n> Shall we?\n>\n> On Sun, Bob wrote:\n>> Maybe " + "long quoted line " * 12 + "\n>>> deeper\n>>>> deepest " + "q" * 120 + "\n")
msg("08-attachments", { "From" => "Files <files@example.org>", "To" => "ann@example.com", "Subject" => "Many attachments",
  "Content-Type" => "multipart/mixed; boundary=\"b\"" },
  "--b\nContent-Type: text/plain; charset=utf-8\n\nAttached.\n" +
  (1..9).map { |i| "--b\nContent-Type: application/pdf\nContent-Disposition: attachment; filename=\"Quarterly report draft #{i} with a very long descriptive filename (final) (2).pdf\"\nContent-Transfer-Encoding: base64\n\nJVBERi0xLjQK\n" }.join + "--b--\n")
msg("09-invitation", { "From" => "Calendar <cal@example.com>", "To" => "ann@example.com", "Subject" => "Invitation: Design review",
  "Content-Type" => "multipart/mixed; boundary=\"b\"" },
  "--b\nContent-Type: text/plain; charset=utf-8\n\nYou are invited.\n--b\nContent-Type: text/calendar; method=REQUEST; charset=utf-8\n\n" \
  "BEGIN:VCALENDAR\nVERSION:2.0\nMETHOD:REQUEST\nBEGIN:VEVENT\nUID:design-1@example.com\nSUMMARY:Design review with a long summary that wraps across the card\n" \
  "DTSTART:20261201T150000Z\nDTEND:20261201T160000Z\nLOCATION:Room 4.12, Building C, " + "far corridor " * 5 + "\nORGANIZER;CN=Cal:mailto:cal@example.com\nEND:VEVENT\nEND:VCALENDAR\n--b--\n")
msg("10-html-only", { "From" => "News <news@letters.example>", "To" => "ann@example.com", "Subject" => "Weekly letter",
  "Content-Type" => "text/html; charset=utf-8" },
  "<html><body><table><tr><td>Col A</td><td>Col B with longer text</td></tr></table><p>Read <a href=\"https://letters.example/a\">the article</a>.</p>" \
  "<ul><li>one</li><li>two</li></ul><img src=\"https://letters.example/pixel.gif\"></body></html>\n")
msg("11-flowed-base64", { "From" => "Ann <ann@example.com>", "To" => "bob@example.org", "Subject" => "format=flowed",
  "Content-Type" => "text/plain; charset=utf-8; format=flowed", "Content-Transfer-Encoding" => "base64" },
  ["This paragraph is sent as format=flowed so the lines end with a space \nand should be joined back into one paragraph by a reader that \nhonours the format.\n\nSecond paragraph.\n"].pack("m"))
msg("12-reply-to-sender", { "From" => "List <list@lists.example>", "Sender" => "bounces@lists.example",
  "Reply-To" => "Real Author <author@example.net>", "To" => "list@lists.example", "Subject" => "[list] question",
  "List-Id" => "<list.lists.example>", "Content-Type" => "text/plain; charset=utf-8" }, "Who answers?\n")
