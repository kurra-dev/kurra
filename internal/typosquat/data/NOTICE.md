# Third-party data in the popular-name lists

The `*_top.txt` files in this directory are lists of popular package names, one
list per ecosystem, built by `cmd/popularnames` from the sources below. They are
embedded in the binary. Each file's header repeats its source and, where one is
stated, its license, so the attribution travels with the data.

Only package names and their order are kept. Everything else a source publishes
(counts, descriptions, owners, links) is discarded, a list is cut to the first
entries of the source's ranking, and a name that is blank or repeats once
normalized for the ecosystem is dropped.

| List | Source | Terms |
| --- | --- | --- |
| `go_top.txt`, `maven_top.txt`, `rubygems_top.txt` | [ecosyste.ms](https://ecosyste.ms) packages API (`packages.ecosyste.ms`): ranked by the number of repositories that depend on a package (Go, Maven) or by total downloads (RubyGems) | Data: [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/) |
| `npm_top.txt` | [npm-high-impact](https://github.com/wooorm/npm-high-impact) by Titus Wormer | MIT, below |
| `pypi_top.txt` | [top-pypi-packages](https://hugovk.github.io/top-pypi-packages/) by Hugo van Kemenade | The project states no license. |
| `cargo_top.txt`, `composer_top.txt`, `docker_top.txt`, `helm_top.txt`, `nuget_top.txt`, `terraform_top.txt` | The registry's own public API (crates.io, Packagist, Docker Hub, Artifact Hub, NuGet search, the Terraform Registry), in the order it ranks by downloads, pulls or stars | The endpoints state no data license. |

`npm_pinned.txt` and `pypi_pinned.txt` are hand-picked names, not third-party
data.

## CC BY-SA 4.0 (ecosyste.ms)

`go_top.txt`, `maven_top.txt` and `rubygems_top.txt` contain names and ranks
taken from ecosyste.ms and are adapted material under
[CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/legalcode). They
are shared under the same license. The changes made are listed above: names and
order only, cut to the first entries, and cleaned of duplicates. The license
applies to those three files and not to the software that reads them.

Source: ecosyste.ms, <https://packages.ecosyste.ms>.

## MIT (npm-high-impact)

`npm_top.txt` takes its names from npm-high-impact.

```
(The MIT License)

Copyright (c) Titus Wormer <tituswormer@gmail.com>

Permission is hereby granted, free of charge, to any person obtaining
a copy of this software and associated documentation files (the
'Software'), to deal in the Software without restriction, including
without limitation the rights to use, copy, modify, merge, publish,
distribute, sublicense, and/or sell copies of the Software, and to
permit persons to whom the Software is furnished to do so, subject to
the following conditions:

The above copyright notice and this permission notice shall be
included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED 'AS IS', WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.
IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY
CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT,
TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE
SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
```
