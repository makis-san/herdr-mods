import unittest

import log_format as log


class Formatting(unittest.TestCase):
    def test_style_only(self):
        source = "\033[2J\033[3J\033[H\033[38;5;3mhello\033[39m\033]52;c;test\a"
        self.assertEqual(log.render(source, False), "hello")
        styled = log.render(source)
        self.assertIn("\033[38;5;3mhello\033[39m", styled)
        self.assertNotIn("2J", styled)
        self.assertNotIn("52;c", styled)
        self.assertNotIn("\033[8m", log.render("\033[8mconceal"))

    def test_bun_and_turbo(self):
        for separator in (":", " "):
            text = "@demo/api" + separator + "dev: 11:35:45.123 INFO  [HTTP] GET /test 200 - 12 ms"
            display = log.render(text)
            self.assertIn("api", display)
            self.assertIn("38;5;78m200", display)
            self.assertIn("38;5;81mINFO", display)
            self.assertEqual(log.render(text, False), text)
        self.assertIn("38;5;203m503", log.render("[HTTP] GET /test 503"))

    def test_json_and_stack(self):
        display = log.render('@demo/templates dev: @demo/templates start:dev: {"severity":"warn","message":"Oops\\u001b[2J","duration_ms":4}')
        self.assertIn("38;5;220mWARN", display)
        self.assertIn("duration_ms", display)
        self.assertNotIn("2J", display)
        self.assertEqual(display.count("templates"), 1)
        self.assertIn("38;5;245mhttp", log.render("@demo/web dev: View@http://localhost:3000/test"))


if __name__ == "__main__":
    unittest.main()
