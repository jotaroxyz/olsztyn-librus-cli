import unittest

from frekwencja.collect import Report, Row
from frekwencja.render import render


class RenderTests(unittest.TestCase):
    def setUp(self):
        rows = [
            Row("Biologia", present=10, late=2, excused=1),
            Row("Matematyka", present=5, excused=2, absent=3, exempt=1),
        ]
        total = Row("Ogółem", present=15, late=2, excused=3, absent=3, exempt=1)
        self.report = Report(
            rows, total, ["Testowe ostrzeżenie."], ["2024-03-04", "2024-03-06"], 17
        )

    def test_plain_output(self):
        text = render(
            self.report,
            late_as_present=True,
            exempt_as_absent=False,
            color=False,
        )
        for expected in (
            "Przedmiot",
            "Ob.",
            "SP",
            "U",
            "NU",
            "ZW",
            "%",
            "Frekwencja ogólna: 73,9%",
            "15 obecności · 2 spóźnień · 6 nieobecności · 1 zwolnień",
            "2024-03-04 – 2024-03-06 · 17 wpisów API",
            "Biologia",
            "92,3%",
            "50,0%",
            "Ogółem",
            "Testowe ostrzeżenie.",
            "Brak wpisu nie jest liczony jako obecność.",
        ):
            self.assertIn(expected, text)
        self.assertNotIn("\x1b[", text)

    def test_color_output(self):
        text = render(
            self.report,
            late_as_present=True,
            exempt_as_absent=False,
            color=True,
        )
        self.assertIn("\x1b[", text)

    def test_empty_report(self):
        report = Report([], Row("Ogółem"), [], [], 0)
        text = render(
            report,
            late_as_present=True,
            exempt_as_absent=False,
            color=False,
        )
        self.assertIn("Brak wpisów", text)
        self.assertIn("Frekwencja ogólna: —", text)
        self.assertIn("Ogółem", text)


if __name__ == "__main__":
    unittest.main()
