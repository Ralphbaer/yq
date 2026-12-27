# Sort Keys

The Sort Keys operator sorts maps by their keys (based on their string value). This operator does not do anything to arrays or scalars (so you can easily recursively apply it to all maps).

Sort is particularly useful for diffing two different yaml documents:

```bash
yq -i -P 'sort_keys(..)' file1.yml
yq -i -P 'sort_keys(..)' file2.yml
diff file1.yml file2.yml
```

An alias must follow its anchor. If alphabetical order changes an alias binding, `sort_keys` keeps same-name declarations in their input order and takes the first available key alphabetically. This also applies to anchors inside arrays, mapping keys and values, and to names declared more than once. The final declaration of each name stays in effect for aliases after the selected map.

For strictly alphabetical keys with aliases expanded, use `explode(.) | sort_keys(..)`. To force alphabetical order in a map while retaining aliases, use `sort_by(key | to_string)`. For scalar-keyed maps throughout a document, use `(.. | select(kind == "map")) |= sort_by(key | to_string)`. Strict ordering can put an alias before its anchor.

When two files are merged, an anchor can be overwritten, moved after its alias, or shadowed by a declaration from the other file. Sorting keeps the bindings in the merged YAML. A strict alphabetical sort in earlier versions could incidentally restore a source file's binding. To retain the values from each file, expand the aliases before merging:

```bash
yq ea '(select(fi == 0) | explode(.)) * (select(fi == 1) | explode(.)) | sort_keys(..)' left.yml right.yml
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

