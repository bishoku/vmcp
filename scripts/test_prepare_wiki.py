import importlib.util
import json
import re
from urllib.parse import unquote, urlsplit
from pathlib import Path
import unittest
import subprocess
import tempfile
import sys

spec = importlib.util.spec_from_file_location('prepare_wiki', Path(__file__).with_name('prepare-wiki.py'))
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class WikiLinksTest(unittest.TestCase):
    def render(self, text):
        root = Path(__file__).resolve().parent.parent
        return module.render(text, root / 'docs/Home.md', root, 'https://github.com/bishoku/vmcp')

    def test_wiki_links_and_anchors(self):
        self.assertEqual(self.render('[a](Development.md#setup) [b](Home.md)'), '[a](Development#setup) [b](Home)')

    def test_repository_files_and_directories(self):
        self.assertEqual(self.render('[a](../README.md#roadmap) [b](../core/)'), '[a](https://github.com/bishoku/vmcp/blob/main/README.md#roadmap) [b](https://github.com/bishoku/vmcp/tree/main/core)')

    def test_maintainer_links_stay_in_repository(self):
        self.assertEqual(
            self.render('[Development](../maintainer/Development.md#run-tests)'),
            '[Development](https://github.com/bishoku/vmcp/blob/main/maintainer/Development.md#run-tests)')

    def test_published_pages_exclude_maintainer_documents(self):
        root = Path(__file__).resolve().parent.parent
        with tempfile.TemporaryDirectory() as output:
            subprocess.run([sys.executable, str(root / 'scripts/prepare-wiki.py'), output],
                           check=True, capture_output=True, text=True)
            published = {page.name for page in Path(output).glob('*.md')}
            self.assertIn('Getting-Started.md', published)
            self.assertIn('Release-Installation.md', published)
            self.assertIn('_Sidebar.md', published)
            maintainer = {page.name for page in (root / 'maintainer').glob('*.md')}
            self.assertFalse(published & maintainer)

    def test_reader_pages_are_discoverable(self):
        docs = Path(__file__).resolve().parent.parent / 'docs'
        pages = {p.name for p in docs.glob('*.md') if not p.name.startswith('_')}
        for index in ('Home.md', '_Sidebar.md'):
            with self.subTest(index=index):
                linked = set(re.findall(r'\]\(([^/#)]+\.md)\)', (docs / index).read_text()))
                self.assertEqual(pages, linked | {'Home.md'})

    def test_document_examples_and_local_targets(self):
        root = Path(__file__).resolve().parent.parent
        docs = root / 'docs'
        for source in [root / 'README.md', *docs.glob('*.md')]:
            # Match the renderer's inline links outside fenced examples.
            fence, language, example = '', '', []
            for number, line in enumerate(source.read_text().splitlines(), 1):
                marker = re.match(r'^ {0,3}(`{3,}|~{3,})(.*)', line)
                if fence:
                    if marker and marker[1].startswith(fence):
                        if language == 'json':
                            with self.subTest(source=source.name, end=number):
                                json.loads('\n'.join(example))
                        fence = ''
                    else:
                        example.append(line)
                    continue
                if marker:
                    fence, language, example = marker[1], marker[2].strip(), []
                    continue
                for target in re.findall(r'\]\(([^\s)]+)\)', line):
                    url = urlsplit(target)
                    if url.scheme or url.netloc or not url.path or url.path.startswith('/'):
                        continue
                    path = source.parent / unquote(url.path)
                    self.assertTrue(path.exists(), f'{source.name}:{number}: missing {target}')
            self.assertFalse(fence, f'{source.name}: unclosed example')

    def test_external_links_and_anchors(self):
        text = '[a](https://example.com/a.md) [b](#setup) [c](mailto:a@example.com)'
        self.assertEqual(self.render(text), text)

    def test_fenced_examples_are_preserved(self):
        for marker in ('```', '~~~~'):
            text = f'{marker}md\n[a](Home.md)\n{marker}\n[a](Home.md)\n'
            self.assertEqual(self.render(text), f'{marker}md\n[a](Home.md)\n{marker}\n[a](Home)\n')


if __name__ == '__main__':
    unittest.main()
