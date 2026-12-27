# Sort Keys

The Sort Keys operator sorts maps by their keys (based on their string value). This operator does not do anything to arrays or scalars (so you can easily recursively apply it to all maps).

Sort is particularly useful for diffing two different yaml documents:

```bash
yq -i -P 'sort_keys(..)' file1.yml
yq -i -P 'sort_keys(..)' file2.yml
diff file1.yml file2.yml
```

`sort_keys` and `sortKeys` sort alphabetically even when that puts an alias before its anchor. Use `sort_keys_preserve_anchors(.)` for a single map or `sort_keys_preserve_anchors(..)` for nested maps.

For a filtered recursive sort, put the filter inside the operator so `yq` can plan the selected maps together, e.g. `sort_keys_preserve_anchors(.. | select(has("image")))`.

This operator uses alphabetical order when each alias still refers to the same anchor and the last declaration of each name stays the same. Otherwise it picks the alphabetically first available key at each step, keeping repeated declarations in their original order. Keys with the same spelling keep their relative order.

Maps with aliases as keys or `!!merge` on a key other than `<<` keep their original order. With `--yaml-fix-merge-anchor-to-spec=false`, a merge can also make key order significant. The map keeps its order unless the operator can verify an empty merge source locally. This includes aliases under a quoted `"<<"` key.

Sorting preserves the bindings in the input YAML. If merging files would overwrite an anchor or move it after an alias, expand aliases in each file first with `explode(.)`, then merge and use `sort_keys(..)`.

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

## Sort keys while preserving YAML anchors
Given a sample.yml file of:
```yaml
c: &c 0
a: *c
b: 2
```
then
```bash
yq 'sort_keys_preserve_anchors(.)' sample.yml
```
will output
```yaml
b: 2
c: &c 0
a: *c
```

## Sort nested maps with anchors
Sorting the anchored keys alphabetically would put `b` before `z`, but `&other` itself contains a reference to `&base`.

Given a sample.yml file of:
```yaml
z: &base
  z: 1
  a: 2
b: &other
  - *base
a: *other
```
then
```bash
yq 'sort_keys_preserve_anchors(..)' sample.yml
```
will output
```yaml
z: &base
  a: 2
  z: 1
b: &other
  - *base
a: *other
```

