# Sort Keys

The Sort Keys operator sorts maps by their keys (based on their string value). This operator does not do anything to arrays or scalars (so you can easily recursively apply it to all maps).

Sort is particularly useful for diffing two different yaml documents:

```bash
yq -i -P 'sort_keys(..)' file1.yml
yq -i -P 'sort_keys(..)' file2.yml
diff file1.yml file2.yml
```

## Preserve YAML anchor bindings

By default, `sort_keys` sorts alphabetically. This can put an alias before its declaration and make YAML output unreadable. For YAML with anchors, use `--yaml-sort-keys-preserve-anchors` to keep each alias bound to the same declaration when the output is read again. Here is the result for `{c: &c 0, a: *c, b: 2}` in `sample.yml`.

```bash
yq --yaml-sort-keys-preserve-anchors 'sort_keys(.)' sample.yml
# {b: 2, c: &c 0, a: *c}
```

The option uses alphabetical order wherever all bindings survive, including the final declaration visible to later aliases. When that order would change a binding, declarations with the same name keep their original order and independent keys are taken alphabetically. YAML keys with the same spelling keep their own values and relative order, including differently typed keys such as `1` and `"1"`.

Maps that use an alias as a key keep their input order so merge expansion preserves explicit overrides. Maps with a key explicitly tagged as a merge under a spelling other than `<<` also keep their order to preserve merge precedence. With legacy merge-key precedence, the map also keeps its order if a `<<` source is nonempty in memory or in the emitted YAML, or if its emptiness cannot be verified within the selected map. After an expression changes an anchor or alias name, legacy expansion can still use the previous in-memory target until the YAML is reopened. A list of two or more merge sources keeps the map in input order, even if each source is empty.

When a merge source that contains aliases is also referenced elsewhere, legacy `explode` can produce different values depending on which reference it visits first. JSON output expands aliases automatically, so sorting can also change the expanded values or fields. Use `--yaml-fix-merge-anchor-to-spec` for consistent merge precedence. When aliases are used as mapping keys, expand the whole document before selecting a subtree. For example, to convert a subtree named `config`:

```bash
yq --yaml-fix-merge-anchor-to-spec --yaml-sort-keys-preserve-anchors -o=json 'explode(..) | sort_keys(.config) | .config' sample.yml
```

For a shared source with string values and distinct JSON member names, convert first to keep the fields from legacy expansion. The second pass uses spec mode so a literal JSON key named `<<` remains an ordinary field. The yq JSON reader uses floating-point numbers. Use a JSON reader that preserves numeric literals for large integers or long decimals.

```bash
yq --yaml-fix-merge-anchor-to-spec=false -o=json '.' sample.yml | yq -p=json -o=json --yaml-fix-merge-anchor-to-spec 'sort_keys(..)'
```

Set `YQ_YAML_SORT_KEYS_PRESERVE_ANCHORS=true` to enable the option in scripts. In Go, use `prefs := yqlib.EvaluationPreferences{SortKeysPreserveAnchors: true}` and `prefs.NewStreamEvaluator()` to select the mode for one evaluator. To set the default for new evaluators, set `yqlib.SortKeysPreserveAnchors` before constructing them. The option can also change key order when converting anchored YAML to JSON.

The option preserves the bindings visible in the YAML being sorted. If a previous merge has already moved, shadowed or removed a declaration, a later reader can still resolve a different value or report an unknown anchor. To keep the values from two original input files, expand their aliases before merging.

```bash
yq ea --yaml-fix-merge-anchor-to-spec --yaml-sort-keys-preserve-anchors '(select(fi == 0) | explode(..)) * (select(fi == 1) | explode(..)) | sort_keys(..)' left.yml right.yml
```

For more advanced sorting, you can use the [sort_by](https://mikefarah.gitbook.io/yq/operators/sort) function on a map, and give it a custom function like `sort_by(key | downcase)`.


## Sort keys of map
Given a sample.yml file of:
```yaml
c: frog
a: blah
b: bing
```
then
```bash
yq 'sort_keys(.)' sample.yml
```
will output
```yaml
a: blah
b: bing
c: frog
```

## Sort keys recursively
Note the array elements are left unsorted, but maps inside arrays are sorted

Given a sample.yml file of:
```yaml
bParent:
  c: dog
  array:
    - 3
    - 1
    - 2
aParent:
  z: donkey
  x:
    - c: yum
      b: delish
    - b: ew
      a: apple
```
then
```bash
yq 'sort_keys(..)' sample.yml
```
will output
```yaml
aParent:
  x:
    - b: delish
      c: yum
    - a: apple
      b: ew
  z: donkey
bParent:
  array:
    - 3
    - 1
    - 2
  c: dog
```

