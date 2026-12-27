# Sort Keys

The Sort Keys operator sorts maps by their keys (based on their string value). This operator does not do anything to arrays or scalars (so you can easily recursively apply it to all maps).

Sort is particularly useful for diffing two different yaml documents:

```bash
yq -i -P 'sort_keys(..)' file1.yml
yq -i -P 'sort_keys(..)' file2.yml
diff file1.yml file2.yml
```

An alias must follow its anchor. If alphabetical order changes an alias binding, `sort_keys` keeps same-name declarations in their input order and takes the first available key alphabetically. This also applies to anchors inside arrays, mapping keys and values, and to names declared more than once. The final declaration of each name stays in effect for aliases after the selected map.

With `--yaml-fix-merge-anchor-to-spec=false`, the position of a merge key (`<<`) can change which value wins. When anchors constrain the sort, conflicting merge entries keep their input precedence. With a merge sequence or a source declared outside the selected map, the fallback can leave the whole map in its original order. This can differ from the value produced by the former alphabetical sort.

To use the previous strict alphabetical ordering with the same expression, pass `--yaml-sort-keys-strict` or set `YQ_YAML_SORT_KEYS_STRICT=true`. Go callers can set `yqlib.SortKeysStrict` before evaluation. The first affected sort prints a warning naming this flag. Strict ordering can put an alias before its anchor. In both modes, keys with identical string representations keep their own values and their relative order.

A merge can overwrite an anchor, move it after its alias, or shadow it with a declaration from another file. Sorting keeps the binding a reader sees in the merged YAML. An older alphabetical sort could incidentally restore a source file's value. For example, if `left.yml` contains `{z: old, a: old}` and `right.yml` contains `{a: &cfg 42, z: *cfg}`, the following command gives `{a: 42, z: 42}`.

```bash
yq ea --yaml-fix-merge-anchor-to-spec '(select(fi == 0) | explode(..)) * (select(fi == 1) | explode(..)) | sort_keys(..)' left.yml right.yml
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

## Sort a map containing an alias
Given a sample.yml file of:
```yaml
c: &c 0
a: *c
b: 2
```
then
```bash
yq 'sort_keys(.)' sample.yml
```
will output
```yaml
b: 2
c: &c 0
a: *c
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

