# Sort Keys

The Sort Keys operator sorts maps by their keys (based on their string value). This operator does not do anything to arrays or scalars (so you can easily recursively apply it to all maps).

Sort is particularly useful for diffing two different yaml documents:

```bash
yq -i -P 'sort_keys(..)' file1.yml
yq -i -P 'sort_keys(..)' file2.yml
diff file1.yml file2.yml
```

When alphabetical order would change which anchor an alias uses, `sort_keys` keeps the definition ahead of its uses. If a name is reused, the definition visible to a later document in the stream keeps its place relative to the other definitions. When a detached merge contains a declaration and an alias to its source, the alias uses the copy in the merged result. This applies when the source document is emitted separately or the result is assigned back into its parent. Editing the original declaration after reparsing then leaves the merged copy untouched.

When assigning an alias by name, put its declaration before its first use in the emitted YAML. An earlier emitted document can supply that name.

If the unsorted merge already fails to preserve its aliases on a YAML round trip, expand each input with `explode(.)` before merging. For strictly alphabetical JSON, use `explode(.) | sort_keys(..)`. To sort scalar keys without checking anchors, use `sort_by(key | to_string)`.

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

## Sort keys with an anchor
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
c: &c 0
a: *c
b: 2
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

