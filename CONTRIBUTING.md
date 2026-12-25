# Contributing to Headroom

Bug reports, ideas and code are welcome. [@Dean86](https://github.com/Dean86) maintains Headroom and decides what goes in, so not every suggestion will be accepted.

## Report a problem or suggest something

[Open an issue](https://github.com/Dean86/headroom/issues) and include:

- what you did, what you expected and what happened
- your Windows and Headroom versions
- the detection name, if your antivirus blocked it

Issues are public. Remove private folder names, project names and user names from text and screenshots, and never post an API key.

If Headroom deleted or offered something it shouldn't have, say so in the title. Those reports come first.

## Suggest a code change

1. For anything bigger than a small fix, open an issue first, so you don't spend time on something that won't be accepted.
2. Fork the repository and make your change on a branch.
3. Keep to the [safety rules](docs/development.md#safety-rules-to-keep). Changes that weaken them won't be accepted.
4. Add or update a test when you change what is scanned, cleaned or refused.
5. Run the [tests](docs/development.md#test), then open a pull request that says what changes for the user.

A new cleanup rule also needs a link to documentation showing that the location is safe to clear. See [how to add one](docs/development.md#add-a-cleanup-rule).

By contributing, you agree that your work is shared under the [MIT License](LICENSE).
